import { afterEach, assert, expect, it, vi } from 'vitest'
import { landingKey, transfers } from '../lib/stores/transfers.svelte'
import { toUserError } from './errors'
import { EventsOn } from './runtime'
import { transferCancel, transferPickFiles, transferPlanUpload, transferUpload } from './transfer'
import { uploads } from './uploads.svelte'

afterEach(() => vi.unstubAllGlobals())

function usePicker(...files: File[]) {
  let connected = false
  const input = Object.assign(new EventTarget(), {
    files,
    setAttribute() {},
    remove() {
      connected = false
    },
    click() {
      expect(connected).toBe(true)
      queueMicrotask(() => input.dispatchEvent(new Event(files.length ? 'change' : 'cancel')))
    },
  })
  vi.stubGlobal('document', {
    createElement: () => input,
    body: {
      append(element: typeof input) {
        expect(element).toBe(input)
        connected = true
      },
    },
  })
  return () => connected
}

it('plans a picked file in an iframe without the secure-context UUID API', async () => {
  const pickerConnected = usePicker(new File(['replacement'], 'collision.txt'))
  vi.stubGlobal('crypto', {})
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ dir: false, kind: 'file' })),
  )

  const ids = await transferPickFiles('Upload')
  expect(pickerConnected()).toBe(false)
  const items = await transferPlanUpload('local', '/tmp', ids)

  expect(items).toEqual([
    expect.objectContaining({
      exists: true,
      existsDir: false,
      name: 'collision.txt',
      replaceCommand: 'Replace /tmp/collision.txt',
    }),
  ])
})

it('releases a native chooser after cancellation', async () => {
  const pickerConnected = usePicker()
  expect(await transferPickFiles('Upload')).toEqual([])
  expect(pickerConnected()).toBe(false)
})

it('reports progress before the host response and aborts the active upload', async () => {
  const source = new File(['payload'], 'new.txt')
  usePicker(source, new File(['other payload'], source.name))
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ code: 'not_found' }, { status: 404 })),
  )
  const request = Object.assign(new EventTarget(), {
    upload: new EventTarget(),
    open: vi.fn(),
    setRequestHeader: vi.fn(),
    send: vi.fn(),
    abort: vi.fn(() => request.dispatchEvent(new Event('abort'))),
  })
  vi.stubGlobal('XMLHttpRequest', function () {
    return request
  })
  const picked = await transferPickFiles('Upload')
  const jobs = await transferUpload(
    'local',
    '/tmp',
    picked.map((local) => ({ local, replace: false })),
  )
  expect(jobs.map(({ dst }) => dst)).toEqual(['/tmp/new.txt', '/tmp/new (1).txt'])
  const [job, next] = jobs
  assert(job && next)
  expect(request.send).toHaveBeenCalledWith(source)

  const progress = vi.fn()
  const done = vi.fn()
  const stopProgress = EventsOn('transfer:progress', progress)
  const stopDone = EventsOn('transfer:done', done)
  let laterID: string | undefined
  try {
    request.upload.dispatchEvent(Object.assign(new Event('progress'), { loaded: 3 }))
    expect(progress).toHaveBeenCalledWith({ jobID: job.id, done: 3, total: 7, bps: 0 })
    expect(done).not.toHaveBeenCalled()
    usePicker(new File(['third payload'], source.name))
    const [local] = await transferPickFiles('Upload')
    assert(local)
    const [later] = await transferUpload('local', '/tmp', [{ local, replace: false }])
    assert(later)
    laterID = later.id
    expect(later.dst).toBe('/tmp/new (2).txt')
    await transferCancel(later.id)
    await transferCancel(next.id)
    expect(done).toHaveBeenCalledWith({ jobID: next.id, canceled: true })
    expect(request.abort).not.toHaveBeenCalled()
    await transferCancel(job.id)
    expect(request.abort).toHaveBeenCalledOnce()
    await vi.waitFor(() => expect(done).toHaveBeenCalledWith({ jobID: job.id, canceled: true }))
    expect(done.mock.calls.filter(([event]) => event.jobID === next.id)).toHaveLength(1)
  } finally {
    if (laterID) await transferCancel(laterID)
    await transferCancel(next.id)
    await transferCancel(job.id)
    stopProgress()
    stopDone()
  }
})

it.each([
  ['policy_denied', 'nocx blocked this action. See the notification in nocx for details.'],
  ['limit_exceeded', 'This action exceeded a Server Panel limit.'],
])('keeps the panel refusal %s until Transfers renders it', async (code, message) => {
  usePicker(new File(['payload'], 'refused.txt'))
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ code: 'not_found' }, { status: 404 })),
  )
  const request = Object.assign(new EventTarget(), {
    upload: new EventTarget(),
    open: vi.fn(),
    setRequestHeader: vi.fn(),
    send: vi.fn(),
    status: 403,
    response: { code },
  })
  vi.stubGlobal('XMLHttpRequest', function () {
    return request
  })
  const done = vi.fn()
  const stop = EventsOn('transfer:done', (event) => {
    assert(event && typeof event === 'object' && 'error' in event)
    done(toUserError(event.error).message)
  })
  try {
    const [local] = await transferPickFiles('Upload')
    assert(local)
    await transferUpload('local', '/tmp', [{ local, replace: false }])
    await vi.waitFor(() => expect(request.send).toHaveBeenCalledOnce())
    request.dispatchEvent(new Event('load'))
    await vi.waitFor(() => expect(done).toHaveBeenCalledWith(message))
  } finally {
    stop()
  }
})

it('holds a second upload in the queue and waits for the host after the last byte', async () => {
  usePicker(new File(['payload'], 'a.txt'), new File(['second payload'], 'b.txt'))
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ code: 'not_found' }, { status: 404 })),
  )
  const sent: (EventTarget & { upload: EventTarget; send: ReturnType<typeof vi.fn> })[] = []
  vi.stubGlobal('XMLHttpRequest', function () {
    const request = Object.assign(new EventTarget(), {
      upload: new EventTarget(),
      open: vi.fn(),
      setRequestHeader: vi.fn(),
      send: vi.fn(),
      abort: () => request.dispatchEvent(new Event('abort')),
      status: 200,
      response: null,
    })
    sent.push(request)
    return request
  })
  const ids = await transferPickFiles('Upload')
  const [a, b] = await transferUpload(
    'local',
    '/tmp',
    ids.map((local) => ({ local, replace: false })),
  )
  assert(a && b)
  const phaseOf = (id: string) => uploads.list.find((u) => u.id === id)?.phase
  const [first] = sent
  assert(first)
  try {
    await vi.waitFor(() => expect(first.send).toHaveBeenCalledOnce())
    // One upload runs; the next waits in the panel's queue and is shown so.
    expect(uploads.list.filter((u) => u.id === a.id || u.id === b.id)).toMatchObject([
      { name: 'a.txt', dst: '/tmp/a.txt', phase: 'sending' },
      { name: 'b.txt', dst: '/tmp/b.txt', phase: 'queued' },
    ])
    first.upload.dispatchEvent(Object.assign(new Event('progress'), { loaded: 3 }))
    expect(uploads.list.find((u) => u.id === a.id)).toMatchObject({
      done: 3,
      total: 7,
      phase: 'sending',
    })
    // Every byte is with the host. The file is not written until it answers.
    first.upload.dispatchEvent(new Event('load'))
    expect(phaseOf(a.id)).toBe('awaiting')
    expect(phaseOf(b.id)).toBe('queued')
    first.dispatchEvent(new Event('load'))
    await vi.waitFor(() => expect(phaseOf(a.id)).toBeUndefined())
    const second = sent[1]
    assert(second)
    await vi.waitFor(() => expect(second.send).toHaveBeenCalledOnce())
    expect(phaseOf(b.id)).toBe('sending')
  } finally {
    await transferCancel(a.id)
    await transferCancel(b.id)
  }
})

it('gives Files a landing counter before the first upload can complete', async () => {
  usePicker(new File(['payload'], 'first.txt'))
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ code: 'not_found' }, { status: 404 })),
  )
  const request = Object.assign(new EventTarget(), {
    upload: new EventTarget(),
    open: vi.fn(),
    setRequestHeader: vi.fn(),
    send: vi.fn(),
    abort: () => request.dispatchEvent(new Event('abort')),
  })
  vi.stubGlobal('XMLHttpRequest', function () {
    return request
  })
  const dir = '/first-upload'
  const key = landingKey('local', dir)
  expect(transfers.landed[key]).toBeUndefined()
  const [local] = await transferPickFiles('Upload')
  assert(local)
  const [job] = await transferUpload('local', dir, [{ local, replace: false }])
  assert(job)
  try {
    expect(transfers.landed[key]).toBe(0)
  } finally {
    await transferCancel(job.id)
    delete transfers.landed[key]
  }
})
