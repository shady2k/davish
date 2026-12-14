import type { Job, UploadItem, UploadRequest } from '../lib/api/transfer'
import { binding, bindingURL } from './bindings'
import { emit, showUnavailable } from './runtime'
import { uploads } from './uploads.svelte'

const picked = new Map<string, File>()
interface Upload {
  job: Job
  controller: AbortController
  started: boolean
}

const inFlight = new Map<string, Upload>()
const reservedDestinations = new Map<string, number>()
let nextFileID = 0
let uploadQueue = Promise.resolve()
let parentOrigin = ''

export function configureTransfers(origin: string) {
  parentOrigin = origin
}

function remember(files: FileList | null) {
  return Array.from(files ?? [], (file) => {
    const id = String(++nextFileID)
    picked.set(id, file)
    return id
  })
}

export function transferPickFiles(title: string): Promise<string[]> {
  picked.clear()
  return new Promise((resolve) => {
    const input = document.createElement('input')
    input.type = 'file'
    input.multiple = true
    input.hidden = true
    input.setAttribute('aria-label', title)
    function finish(ids: string[]) {
      input.remove()
      resolve(ids)
    }
    input.addEventListener('change', () => finish(remember(input.files)), { once: true })
    input.addEventListener('cancel', () => finish([]), { once: true })
    // Keep the input in the document while the native chooser owns the gesture.
    document.body.append(input)
    input.click()
  })
}

export function transferPickFolder() {
  showUnavailable('Folder uploads are unavailable in the Server Panel. Choose files to upload.')
  return Promise.resolve('')
}

function join(dir: string, name: string) {
  return dir.replace(/\/$/, '') + '/' + name
}

async function exists(serverID: string, path: string) {
  try {
    return await binding<{ dir: boolean; kind: string }>('FilesStat', serverID, path)
  } catch (error) {
    if (error && typeof error === 'object' && 'code' in error && error.code === 'not_found') {
      return undefined
    }
    throw error
  }
}

export async function transferPlanUpload(
  serverID: string,
  dir: string,
  ids: string[],
): Promise<UploadItem[]> {
  const items: UploadItem[] = []
  for (const id of ids) {
    const file = picked.get(id)
    if (!file) continue
    const path = join(dir, file.name)
    const target = await exists(serverID, path)
    items.push({
      local: id,
      name: file.name,
      size: file.size,
      dir: false,
      exists: !!target,
      existsDir: target?.dir ?? false,
      replaceCommand: target?.kind === 'file' ? `Replace ${path}` : undefined,
    })
  }
  return items
}

function destinationKey(serverID: string, path: string) {
  return JSON.stringify([serverID, path])
}

function reserveDestination(key: string) {
  reservedDestinations.set(key, (reservedDestinations.get(key) ?? 0) + 1)
}

function releaseDestination(key: string) {
  const remaining = (reservedDestinations.get(key) ?? 1) - 1
  if (remaining === 0) reservedDestinations.delete(key)
  else reservedDestinations.set(key, remaining)
}

async function reserveUnusedName(serverID: string, dir: string, name: string) {
  const dot = name.lastIndexOf('.')
  const stem = dot > 0 ? name.slice(0, dot) : name
  const ext = dot > 0 ? name.slice(dot) : ''
  for (let i = 0; i < 100; i++) {
    const candidate = i === 0 ? name : `${stem} (${i})${ext}`
    const path = join(dir, candidate)
    const key = destinationKey(serverID, path)
    if (reservedDestinations.has(key)) continue
    reserveDestination(key)
    try {
      if (!(await exists(serverID, path))) return candidate
    } catch (error) {
      releaseDestination(key)
      throw error
    }
    releaseDestination(key)
  }
  throw { code: 'FS_EXISTS', message: 'No available name for this upload.' }
}

export async function transferUpload(
  serverID: string,
  dir: string,
  requests: UploadRequest[],
): Promise<Job[]> {
  // Load the stores after the panel has installed its runtime.
  const { landingKey, transfers } = await import('../lib/stores/transfers.svelte')
  const planned = []
  try {
    for (const { local, replace } of requests) {
      const file = picked.get(local)
      picked.delete(local)
      if (!file) continue
      const name = replace ? file.name : await reserveUnusedName(serverID, dir, file.name)
      const dst = join(dir, name)
      if (replace) reserveDestination(destinationKey(serverID, dst))
      const job: Job = {
        id: local,
        kind: 'upload',
        serverID,
        name,
        src: file.name,
        dst,
        dir: false,
      }
      planned.push({ file, job })
      // The strip says an upload is queued before the first byte moves.
      uploads.begin(job)
    }
  } catch (error) {
    for (const { job } of planned) {
      releaseDestination(destinationKey(job.serverID, job.dst))
      uploads.end(job.id)
    }
    throw error
  }
  if (planned.length > 0) {
    // The applet refreshes when a known folder's landing counter changes.
    transfers.landed[landingKey(serverID, dir)] ??= 0
  }
  for (const { file, job } of planned) {
    const upload = { job, controller: new AbortController(), started: false }
    inFlight.set(job.id, upload)
    uploadQueue = uploadQueue.then(() => uploadFile(upload, file))
  }
  return planned.map(({ job }) => job)
}

async function uploadFile(upload: Upload, file: File) {
  const { job, controller } = upload
  const { signal } = controller
  // Queued cancellation already released the destination and notified Transfers.
  if (signal.aborted) return
  upload.started = true
  let error: unknown
  try {
    uploads.advance(job.id, 0, file.size)
    emit('transfer:progress', { jobID: job.id, done: 0, total: file.size, bps: 0 })
    await new Promise<void>((resolve, reject) => {
      const request = new XMLHttpRequest()
      request.open('POST', bindingURL('FilesUpload'))
      request.setRequestHeader('Content-Type', 'application/octet-stream')
      request.setRequestHeader('X-Panel-Path', encodeURIComponent(job.dst))
      request.setRequestHeader('X-Panel-Host', job.serverID)
      request.responseType = 'json'
      const abort = () => request.abort()
      request.addEventListener('loadend', () => signal.removeEventListener('abort', abort))
      request.addEventListener('abort', () => reject(signal.reason))
      request.addEventListener('error', () =>
        reject(new Error('The panel upload connection ended.')),
      )
      request.addEventListener('load', () => {
        if (request.status === 200) resolve()
        else reject(request.response ?? new Error('The panel upload failed.'))
      })
      request.upload.addEventListener('progress', (event) => {
        uploads.advance(job.id, event.loaded, file.size)
        emit('transfer:progress', { jobID: job.id, done: event.loaded, total: file.size, bps: 0 })
      })
      // The last byte is handed to the transport here; the host may still be
      // asking the desktop whether it may act, or writing the file. The strip
      // says it is waiting rather than calling the upload done.
      request.upload.addEventListener('load', () => uploads.waiting(job.id))
      signal.addEventListener('abort', abort, { once: true })
      request.send(file)
    })
    emit('transfer:progress', { jobID: job.id, done: file.size, total: file.size, bps: 0 })
  } catch (failure) {
    error = failure
  } finally {
    inFlight.delete(job.id)
    uploads.end(job.id)
    releaseDestination(destinationKey(job.serverID, job.dst))
  }
  if (signal.aborted) emit('transfer:done', { jobID: job.id, canceled: true })
  else emit('transfer:done', { jobID: job.id, error })
}

export async function transferDownload(serverID: string, paths: string[]): Promise<Job[]> {
  for (const path of paths) {
    const ticket = await binding<string>('FilesDownload', serverID, path)
    // WebKit treats Wails' custom scheme as an opaque target origin. The
    // coordinator also checks the sender frame, origin and one-use ticket.
    const target = new URL(parentOrigin).origin === 'null' ? '*' : parentOrigin
    window.parent.postMessage({ type: 'davish.panel.save-download', ticket }, target)
  }
  return []
}

export function transferCopy(): Promise<Job[]> {
  showUnavailable('The Server Panel is bound to one host.')
  return Promise.resolve([])
}

export async function transferCancel(jobID: string) {
  const upload = inFlight.get(jobID)
  if (!upload) return
  upload.controller.abort()
  if (!upload.started) {
    inFlight.delete(jobID)
    uploads.end(jobID)
    releaseDestination(destinationKey(upload.job.serverID, upload.job.dst))
    emit('transfer:done', { jobID, canceled: true })
  }
}
export const transferReveal = () => Promise.resolve()

export function registerDropTarget(element: Element, handle: (ids: string[]) => void) {
  function drag(event: Event) {
    event.preventDefault()
  }
  function drop(event: Event) {
    event.preventDefault()
    if (event instanceof DragEvent && event.dataTransfer) {
      picked.clear()
      handle(remember(event.dataTransfer.files))
    }
  }
  element.addEventListener('dragover', drag)
  element.addEventListener('drop', drop)
  return () => {
    element.removeEventListener('dragover', drag)
    element.removeEventListener('drop', drop)
  }
}
