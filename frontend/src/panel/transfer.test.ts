import { afterEach, assert, expect, it, vi } from 'vitest'
import { EventsOn } from './runtime'
import { transferCancel, transferPickFiles, transferPlanUpload, transferUpload } from './transfer'

afterEach(() => vi.unstubAllGlobals())

function usePicker(...files: File[]) {
  const input = Object.assign(new EventTarget(), {
    files,
    setAttribute() {},
    click() {
      input.dispatchEvent(new Event('change'))
    },
  })
  vi.stubGlobal('document', { createElement: () => input })
}

it('plans a picked file in an iframe without the secure-context UUID API', async () => {
  usePicker(new File(['replacement'], 'collision.txt'))
  vi.stubGlobal('crypto', {})
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ dir: false, kind: 'file' })),
  )

  const ids = await transferPickFiles('Upload')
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
  try {
    request.upload.dispatchEvent(Object.assign(new Event('progress'), { loaded: 3 }))
    expect(progress).toHaveBeenCalledWith({ jobID: job.id, done: 3, total: 7, bps: 0 })
    expect(done).not.toHaveBeenCalled()
    await transferCancel(next.id)
    await transferCancel(job.id)
    expect(request.abort).toHaveBeenCalledOnce()
    await vi.waitFor(() => expect(done).toHaveBeenCalledWith({ jobID: job.id, canceled: true }))
  } finally {
    stopProgress()
    stopDone()
  }
})
