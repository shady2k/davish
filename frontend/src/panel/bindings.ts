import type { SysmonStatus } from '../lib/api/events'
import { emit, EventsOn, showUnavailable } from './runtime'

export interface Bootstrap {
  host: string
  module: string
  parentOrigin: string
  theme: 'light' | 'dark'
  hostKind: 'local' | 'ssh'
  serverID: string
}

export const bindingURL = (name: string) => './api/bindings/' + encodeURIComponent(name)

export async function binding<T>(name: string, ...args: unknown[]): Promise<T> {
  const response = await request(name, args)
  return (await response.json()) as T
}

async function request(name: string, args: unknown[], signal?: AbortSignal) {
  const response = await fetch(bindingURL(name), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(args),
    credentials: 'omit',
    signal,
  })
  if (!response.ok) throw (await response.json()) as unknown
  return response
}

async function stream(
  name: string,
  args: unknown[],
  signal: AbortSignal,
  { localMonitor = false, logsAsRoot = false } = {},
) {
  const response = await request(name, args, signal)
  if (!response.body) throw new Error('The panel stream did not start.')
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
  let rest = ''
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      const lines = (rest + value).split('\n')
      rest = lines.pop() ?? ''
      for (const line of lines) {
        const frame = JSON.parse(line) as { event: string; value: unknown }
        switch (frame.event) {
          case 'logs:end':
            await emitLogEnd(frame.value as LogEnd, logsAsRoot)
            break
          case 'sysmon:status': {
            const { failure, ...status } = frame.value as SysmonStatus & { failure?: unknown }
            if (localMonitor && status.state === 'unsupported' && !status.os) {
              status.state = 'error'
              status.message =
                navigator.language.toLowerCase().split('-')[0] === 'ru'
                  ? 'Сборщик локальных метрик недоступен.'
                  : 'The local metrics collector is unavailable.'
              emit('panel:monitor-collector-unavailable', status.message)
            } else if (failure) {
              status.message = (await panelUserError(failure)).message
              showUnavailable(status.message)
            }
            emit(frame.event, status)
            break
          }
          default:
            emit(frame.event, frame.value)
        }
      }
    }
  } finally {
    reader.releaseLock()
  }
}

interface LogEnd {
  streamID: string
  error?: unknown
}

async function emitLogEnd(event: LogEnd, asRoot: boolean) {
  // nocx owns authentication once a Logs stream starts as root.
  const error = event.error ? await panelUserError(event.error) : undefined
  if (
    asRoot &&
    (error?.code === 'CMD_NEEDS_ROOT' ||
      error?.code === 'SUDO_PASSWORD_REQUIRED' ||
      error?.code === 'SUDO_PASSWORD_WRONG')
  ) {
    emit('logs:end', { ...event, error: { code: 'CMD_FAILED', message: error.detail } })
    return
  }
  // LogsApp checks for a lost connection before formatting other failures.
  emit('logs:end', error?.code === 'CONN_NOT_CONNECTED' ? { ...event, error } : event)
}

async function panelUserError(error: unknown) {
  // The applet runtime and locale must load after window.runtime is installed.
  const { toUserError } = await import('./errors')
  return toUserError(error)
}

export function installBindings(boot: Bootstrap) {
  let monitor: AbortController | undefined
  let watches = 0
  const logs = new Map<string, AbortController>()
  const searches = new Map<string, AbortController>()
  function startLog(serverID: string, source: object, asRoot: boolean) {
    const id = crypto.randomUUID()
    const controller = new AbortController()
    logs.set(id, controller)
    void stream('LogsFollow', [id, { ...source, serverID, asRoot }], controller.signal, {
      logsAsRoot: asRoot,
    })
      .catch(async (error: unknown) => {
        if (!controller.signal.aborted) await emitLogEnd({ streamID: id, error }, asRoot)
      })
      .finally(() => logs.delete(id))
    return Promise.resolve({ streamID: id, sudo: '' })
  }
  if (boot.module === 'ollama' && boot.hostKind === 'local') {
    const events = new AbortController()
    window.addEventListener('pagehide', () => events.abort(), { once: true })
    void stream('OllamaEvents', [], events.signal).catch(async (error: unknown) => {
      if (!events.signal.aborted) showUnavailable((await panelUserError(error)).message)
    })
  }
  const app = {
    async FilesSearch(serverID: string, query: object, token: string) {
      const controller = new AbortController()
      searches.set(token, controller)
      try {
        const response = await request('FilesSearch', [serverID, query, token], controller.signal)
        const result: unknown = await response.json()
        controller.signal.throwIfAborted()
        return result
      } catch (error) {
        if (controller.signal.aborted) throw { code: 'search_stopped' }
        throw error
      } finally {
        if (searches.get(token) === controller) searches.delete(token)
      }
    },
    FilesCancelSearch(token: string) {
      searches.get(token)?.abort()
      return Promise.resolve()
    },
    MonitorWatch(serverID: string) {
      if (++watches === 1) {
        monitor = new AbortController()
        const { signal } = monitor
        void stream('MonitorWatch', [serverID], signal, {
          localMonitor: boot.hostKind === 'local',
        }).catch(async (error: unknown) => {
          if (!signal.aborted) {
            const { message } = await panelUserError(error)
            showUnavailable(message)
            emit('sysmon:status', { serverID, state: 'error', message })
          }
        })
      }
      return Promise.resolve()
    },
    MonitorUnwatch() {
      if (watches > 0 && --watches === 0) monitor?.abort()
      return Promise.resolve()
    },
    MonitorSetIdle: () => Promise.resolve(),
    LogsStart: (id: string, source: object) => startLog(id, source, false),
    LogsStartAsRoot: (id: string, source: object) => startLog(id, source, true),
    LogsStop(id: string) {
      const controller = logs.get(id)
      if (controller) {
        controller.abort()
        emit('logs:end', { streamID: id })
      }
      return Promise.resolve()
    },
    ListServers: () => Promise.resolve([serverView(boot)]),
  }
  Object.assign(window, {
    runtime: { EventsOn },
    go: {
      app: {
        App: new Proxy(app, {
          get(target, name, receiver) {
            if (Reflect.has(target, name)) return Reflect.get(target, name, receiver) as unknown
            return (...args: unknown[]) => binding(String(name), ...args)
          },
        }),
      },
    },
  })
}

export function serverView(boot: Bootstrap) {
  return {
    id: boot.serverID,
    name: boot.host,
    host: boot.host,
    port: 0,
    user: '',
    auth: 'agent' as const,
    hasPassword: false,
    hasPassphrase: false,
    state: 'connected' as const,
  }
}
