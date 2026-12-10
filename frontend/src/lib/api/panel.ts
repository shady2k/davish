// The embedded document calls only the bindings mounted for its own module.
// The launcher-selected host is captured by the Go binding, never an operand.
export async function panelBinding<T>(name: string, ...args: unknown[]): Promise<T> {
  return panelBindingWithSignal(name, undefined, ...args)
}

export async function panelBindingWithSignal<T>(
  name: string,
  signal: AbortSignal | undefined,
  ...args: unknown[]
): Promise<T> {
  const response = await fetch('./api/bindings/' + name, {
    method: 'POST',
    credentials: 'omit',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(args),
    signal,
  })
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
