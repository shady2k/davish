import { afterEach, expect, it, vi } from 'vitest'
import { panelStream } from '../../lib/api/panel'
import { follow } from './stream'

vi.mock('../../lib/api/panel', () => ({ panelStream: vi.fn() }))

afterEach(() => vi.unstubAllEnvs())

it('cancels a panel follow before its first packet and ignores late data and failure', async () => {
  vi.stubEnv('MODE', 'panel')
  let receive: (value: { line?: string; end?: boolean }) => void = () => {}
  let fail: (error: Error) => void = () => {}
  const controller = new AbortController()
  vi.mocked(panelStream<{ line?: string; end?: boolean }>).mockImplementation(
    (_name, _args, signal, onPacket) => {
      expect(signal).toBe(controller.signal)
      receive = onPacket
      return new Promise((_resolve, reject) => {
        fail = reject
      })
    },
  )
  const handlers = { lines: vi.fn(), end: vi.fn() }
  const starting = follow('host', { kind: 'journal', target: '' }, handlers, false, controller)
  controller.abort()
  receive({ line: 'late line' })
  receive({ end: true })
  fail(new Error('late error'))
  await starting
  expect(handlers.lines).not.toHaveBeenCalled()
  expect(handlers.end).not.toHaveBeenCalled()
})
