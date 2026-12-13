import type { Job, UploadItem, UploadRequest } from '../lib/api/transfer'
import { binding, bindingURL } from './bindings'
import { emit, showUnavailable } from './runtime'

const picked = new Map<string, File>()
const uploads = new Map<string, AbortController>()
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
    input.setAttribute('aria-label', title)
    input.addEventListener('change', () => resolve(remember(input.files)), { once: true })
    input.addEventListener('cancel', () => resolve([]), { once: true })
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

async function unusedName(serverID: string, dir: string, name: string, reserved: Set<string>) {
  const dot = name.lastIndexOf('.')
  const stem = dot > 0 ? name.slice(0, dot) : name
  const ext = dot > 0 ? name.slice(dot) : ''
  for (let i = 0; i < 100; i++) {
    const candidate = i === 0 ? name : `${stem} (${i})${ext}`
    if (!reserved.has(candidate) && !(await exists(serverID, join(dir, candidate))))
      return candidate
  }
  throw { code: 'FS_EXISTS', message: 'No available name for this upload.' }
}

export async function transferUpload(
  serverID: string,
  dir: string,
  requests: UploadRequest[],
): Promise<Job[]> {
  const planned = []
  const reserved = new Set<string>()
  for (const { local, replace } of requests) {
    const file = picked.get(local)
    picked.delete(local)
    if (!file) continue
    const name = replace ? file.name : await unusedName(serverID, dir, file.name, reserved)
    reserved.add(name)
    const dst = join(dir, name)
    const job: Job = { id: local, kind: 'upload', serverID, name, src: file.name, dst, dir: false }
    planned.push({ file, job })
  }
  for (const { file, job } of planned) {
    const controller = new AbortController()
    uploads.set(job.id, controller)
    uploadQueue = uploadQueue.then(() => uploadFile(job, file, controller.signal))
  }
  return planned.map(({ job }) => job)
}

async function uploadFile(job: Job, file: File, signal: AbortSignal) {
  try {
    if (signal.aborted) return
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
        else reject(request.response)
      })
      request.upload.addEventListener('progress', (event) => {
        emit('transfer:progress', { jobID: job.id, done: event.loaded, total: file.size, bps: 0 })
      })
      signal.addEventListener('abort', abort, { once: true })
      request.send(file)
    })
    emit('transfer:progress', { jobID: job.id, done: file.size, total: file.size, bps: 0 })
    emit('transfer:done', { jobID: job.id })
  } catch (error) {
    if (!signal.aborted) {
      const { toUserError } = await import('./errors')
      if (!signal.aborted) emit('transfer:done', { jobID: job.id, error: toUserError(error) })
    }
  } finally {
    if (signal.aborted) emit('transfer:done', { jobID: job.id, canceled: true })
    uploads.delete(job.id)
  }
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
  uploads.get(jobID)?.abort()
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
