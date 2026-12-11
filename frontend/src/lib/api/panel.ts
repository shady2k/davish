import { lang, t, type Lang } from '../i18n'
import { transportTruncated, transportUnsupported } from '../i18n/panel'
import { toUserError, type ErrorCode } from './errors'

// The embedded document calls only the bindings mounted for its own module.
// The launcher-selected host is captured by the Go binding, never an operand.
export async function panelBinding<T>(name: string, ...args: unknown[]): Promise<T> {
  const response = await fetch('./api/bindings/' + name, {
    method: 'POST',
    credentials: 'omit',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(args),
  })
  if (response.status === 404)
    throw { code: 'PLATFORM_UNSUPPORTED', message: 'This action requires the desktop app.' }
  const body: unknown = await response.json()
  if (!response.ok) throw body
  return body as T
}

export async function panelStream<T>(
  name: string,
  args: unknown,
  signal: AbortSignal,
  receive: (value: T) => boolean | void,
): Promise<void> {
  const response = await fetch('./api/bindings/' + name, {
    method: 'POST',
    credentials: 'omit',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(args),
    signal,
  })
  if (!response.ok) throw await response.json()
  if (!response.body) throw new Error('missing panel response stream')
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let pending = ''
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      const lines = (pending + decoder.decode(value, { stream: true })).split('\n')
      pending = lines.pop() ?? ''
      for (const line of lines) {
        if (receive(JSON.parse(line) as T) === false) return
      }
    }
  } finally {
    await reader.cancel().catch(() => {})
    reader.releaseLock()
  }
}

// Supply the generated applet bindings without installing a desktop runtime.
export function installPanelBindings() {
  const calls = new Proxy(Object.create(null) as Record<string, unknown>, {
    get(_target, name) {
      if (typeof name !== 'string' || !/^[A-Z][A-Za-z]+$/.test(name)) return undefined
      return (...args: unknown[]) => panelBinding(name, ...args)
    },
  })
  Object.defineProperty(window, 'go', { value: { app: { App: calls } } })
}

// A named cause names the sentence; the bridge's own message is Go's text,
// which belongs in the log. A cause nobody named leaves the status without a
// message, so the applet falls back to its own localised hint instead of
// printing Go's words.
const STATUS_REASONS: Record<string, Record<Lang, string>> = {
  'transport-unsupported': transportUnsupported,
  'transport-truncated': transportTruncated,
}

export function statusText(reason: string | undefined): string | undefined {
  if (!reason) return undefined
  const line = STATUS_REASONS[reason]
  if (line) return line[lang]
  // A coded failure (internal/apperr) already has a sentence of its own.
  return Object.hasOwn(t.errors, reason) ? t.errors[reason as ErrorCode] : undefined
}

/** The Monitor status a failed launch stream leaves: the reader's sentence, never the report's detail. */
export function streamFailureStatus(err: unknown): { state: 'error'; message: string } {
  return { state: 'error', message: toUserError(err).message }
}
