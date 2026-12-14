import { afterEach, expect, it, vi } from 'vitest'
import { installBindings } from './bindings'
import { EventsOn } from './runtime'
import { toUserError } from './errors'
import { t } from '../lib/i18n'

function setup(
  event: string,
  value: (args: string[]) => object,
  hostKind: 'local' | 'ssh' = 'ssh',
) {
  const win = {} as {
    go: {
      app: {
        App: {
          LogsStart: (id: string, source: object) => Promise<unknown>
          LogsStartAsRoot: (id: string, source: object) => Promise<unknown>
          MonitorWatch: (id: string) => Promise<unknown>
        }
      }
    }
  }
  vi.stubGlobal('window', win)
  vi.stubGlobal('fetch', (_url: string, opts: RequestInit) => {
    const args = JSON.parse(String(opts.body)) as string[]
    return Promise.resolve(new Response(JSON.stringify({ event, value: value(args) }) + '\n'))
  })
  installBindings({
    host: 'host',
    module: 'test',
    parentOrigin: 'https://localhost',
    theme: 'dark',
    hostKind,
    serverID: 'panel',
  })
  return win.go.app.App
}

function nextEvent(name: string) {
  return new Promise<unknown>((resolve) => {
    const off = EventsOn(name, (event) => {
      off()
      resolve(event)
    })
  })
}

afterEach(() => vi.unstubAllGlobals())

it.each(['disconnected', 'policy_denied'])('delivers a Logs end event for %s', async (code) => {
  const app = setup('logs:end', ([streamID]) => ({ streamID, error: { code, message: code } }))
  const ended = nextEvent('logs:end')
  const started = (await app.LogsStart('panel', { kind: 'journal', target: 'test.service' })) as {
    streamID: string
  }
  const event = (await ended) as { streamID: string; error: { code: string } }
  expect(event.streamID).toBe(started.streamID)
  if (code === 'disconnected') {
    expect(event.error.code).toBe('CONN_NOT_CONNECTED')
  } else {
    expect(toUserError(event.error).message).toContain('nocx blocked this action')
  }
})

it('preserves a request to start the first Logs stream as root', async () => {
  const app = setup('logs:end', ([streamID]) => ({
    streamID,
    error: { code: 'CMD_NEEDS_ROOT', message: 'root required' },
  }))
  const ended = nextEvent('logs:end')
  await app.LogsStart('panel', { kind: 'journal', target: 'test.service' })
  expect(await ended).toMatchObject({ error: { code: 'CMD_NEEDS_ROOT' } })
})

it.each(['CMD_NEEDS_ROOT', 'SUDO_PASSWORD_REQUIRED', 'SUDO_PASSWORD_WRONG'])(
  'reports a terminal Logs failure for %s after starting as root',
  async (code) => {
    const app = setup('logs:end', ([streamID]) => ({ streamID, error: { code, message: code } }))
    const ended = nextEvent('logs:end')
    await app.LogsStartAsRoot('panel', { kind: 'journal', target: 'test.service' })
    expect(await ended).toMatchObject({ error: { code: 'CMD_FAILED' } })
  },
)

it('makes a remote Monitor refusal visible through the panel notice', async () => {
  const app = setup('sysmon:status', ([serverID]) => ({
    serverID,
    state: 'error',
    os: 'linux',
    failure: { code: 'helper_unavailable', message: 'helper_unavailable' },
  }))
  const notice = nextEvent('panel:notice')
  const status = nextEvent('sysmon:status')
  await app.MonitorWatch('panel')
  const message = 'The nocx helper is unavailable on this host.'
  expect(await notice).toBe(message)
  expect(await status).toEqual({ serverID: 'panel', state: 'error', os: 'linux', message })
})

it.each([
  ['en-US', 'The local metrics collector is unavailable.'],
  ['ru-RU', 'Сборщик локальных метрик недоступен.'],
])('explains unavailable local Monitor readings in %s', async (language, message) => {
  vi.stubGlobal('navigator', { language })
  const app = setup('sysmon:status', ([serverID]) => ({ serverID, state: 'unsupported' }), 'local')
  const notice = nextEvent('panel:monitor-collector-unavailable')
  const status = nextEvent('sysmon:status')
  await app.MonitorWatch('local')
  expect(await status).toEqual({ serverID: 'local', state: 'error', message })
  expect(await notice).toBe(message)
})

it('delivers local Ollama events and leaves the remote panel disconnected from Ollama', async () => {
  const fetch = vi.fn(() =>
    Promise.resolve(new Response('{"event":"ollama:chat","value":{"streamID":"proof"}}\n')),
  )
  vi.stubGlobal('window', { addEventListener: vi.fn() })
  vi.stubGlobal('fetch', fetch)
  const boot = {
    host: 'host',
    module: 'ollama',
    parentOrigin: 'https://localhost',
    theme: 'dark',
    serverID: 'panel',
  } as const
  installBindings({ ...boot, hostKind: 'ssh' })
  expect(fetch).not.toHaveBeenCalled()

  const progress = nextEvent('ollama:chat')
  installBindings({ ...boot, hostKind: 'local' })
  expect(await progress).toEqual({ streamID: 'proof' })
  expect(fetch).toHaveBeenCalledWith(
    './api/bindings/OllamaEvents',
    expect.objectContaining({ body: '[]' }),
  )
})

it('cancels the active Files search request through its original token', async () => {
  setup('unused', () => ({}))
  vi.stubGlobal(
    'fetch',
    (_url: string, options: RequestInit) =>
      new Promise<Response>((_resolve, reject) => {
        options.signal?.addEventListener('abort', () => reject(options.signal?.reason), {
          once: true,
        })
      }),
  )
  const { go } = window as unknown as {
    go: {
      app: {
        App: {
          FilesSearch: (id: string, query: object, token: string) => Promise<unknown>
          FilesCancelSearch: (token: string) => Promise<void>
        }
      }
    }
  }
  const app = go.app.App
  const search = app.FilesSearch(
    'panel',
    { dir: '/fixture', mode: 'name', query: 'notes' },
    'search',
  )
  const cancelled = expect(
    search.catch((error: unknown) => toUserError(error).message),
  ).resolves.toBe(t.files.searchStopped)
  await app.FilesCancelSearch('search')
  await cancelled
})
