import { describe, expect, it } from 'vitest'

import { launcherTheme } from './panelTheme'

const parent = {} as Window
const sibling = {} as Window
const origin = 'https://launcher.example'
const message = (source: Window, origin: string, data: unknown) =>
  ({ source, origin, data }) as MessageEvent<unknown>

describe('embedded theme', () => {
  it('accepts light and dark updates from the launcher', () => {
    for (const theme of ['light', 'dark']) {
      expect(
        launcherTheme(
          message(parent, origin, { type: 'davish.panel.theme', theme }),
          parent,
          origin,
        ),
      ).toBe(theme)
    }
  })

  it('rejects updates from other windows, origins, and message types', () => {
    const update = { type: 'davish.panel.theme', theme: 'dark' }
    expect(launcherTheme(message(sibling, origin, update), parent, origin)).toBeUndefined()
    expect(
      launcherTheme(message(parent, 'https://elsewhere.example', update), parent, origin),
    ).toBeUndefined()
    expect(launcherTheme(message(parent, 'null', update), parent, origin)).toBeUndefined()
    expect(
      launcherTheme(message(parent, origin, { ...update, theme: 'system' }), parent, origin),
    ).toBeUndefined()
    expect(
      launcherTheme(message(parent, origin, { ...update, type: 'command' }), parent, origin),
    ).toBeUndefined()
  })

  it('accepts an opaque launcher origin for a desktop scheme', () => {
    expect(
      launcherTheme(
        message(parent, 'null', { type: 'davish.panel.theme', theme: 'dark' }),
        parent,
        'wails://localhost',
      ),
    ).toBe('dark')
  })
})
