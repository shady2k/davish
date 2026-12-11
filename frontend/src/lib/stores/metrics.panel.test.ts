import { afterEach, describe, expect, it, vi } from 'vitest'

import { t } from '../i18n'

const panel = vi.hoisted(() => ({ stream: vi.fn() }))

vi.mock('../api/panel', async (original) => ({
  ...(await original<typeof import('../api/panel')>()),
  panelStream: panel.stream,
}))
vi.mock('../api/runtime', () => ({ hasRuntime: false }))

type Receive = (packet: unknown) => void

/** metrics reads the mode when it loads, so the stub comes before the import. */
async function start() {
  vi.stubEnv('MODE', 'panel')
  const { metrics } = await import('./metrics.svelte')
  return metrics
}

/** Answers MonitorWatch with the packets the launcher would send. */
function serve(packets: unknown[]) {
  panel.stream.mockImplementation((_name, _args, _signal, receive: Receive) => {
    for (const packet of packets) receive(packet)
    return new Promise(() => {}) // an open stream, as MonitorWatch keeps it
  })
}

describe('the panel collector', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
    vi.resetModules()
    panel.stream.mockReset()
  })

  it('drops the Go text of a status whose cause nobody named', async () => {
    serve([
      {
        event: 'sysmon:status',
        value: {
          state: 'error',
          os: 'linux',
          message: 'read script output: transport operation unsupported',
        },
      },
    ])
    const metrics = await start()
    const stop = metrics.watch('panel')
    await vi.waitFor(() => expect(metrics.statusOf('panel')?.state).toBe('error'))
    // No message at all, so the applet shows its own localised hint.
    expect(metrics.statusOf('panel')?.message).toBeUndefined()
    stop()
  })

  it('says a coded cause in the catalogue, not in its Go text', async () => {
    serve([
      {
        event: 'sysmon:status',
        value: {
          state: 'error',
          os: 'linux',
          message: 'read script output: PANEL_POLICY_DENIED: panel host refused the operation',
          reason: 'PANEL_POLICY_DENIED',
        },
      },
    ])
    const metrics = await start()
    const stop = metrics.watch('panel')
    await vi.waitFor(() =>
      expect(metrics.statusOf('panel')?.message).toBe(t.errors.PANEL_POLICY_DENIED),
    )
    stop()
  })

  it('shows a failed launch stream as the reader’s sentence, not the report’s detail', async () => {
    panel.stream.mockReturnValue(
      Promise.reject({
        code: 'INTERNAL',
        message: 'panel stream failed: connection reset by peer',
      }),
    )
    const metrics = await start()
    const stop = metrics.watch('panel')
    await vi.waitFor(() => expect(metrics.statusOf('panel')?.message).toBe(t.errors.INTERNAL))
    expect(metrics.statusOf('panel')?.message).not.toContain('connection reset')
    stop()
  })
})
