import { render } from 'svelte/server'
import { describe, expect, it, vi } from 'vitest'

// The component reads the window it belongs to through Svelte's context,
// which needs a parent component; the frame sets the same fields Panel.svelte
// sets, so rendering it directly tests the markup the browser receives.
const frame = vi.hoisted(() => ({ embedded: false }))

vi.mock('./context', () => ({
  getWindowContext: () => ({
    win: {
      id: 'panel',
      appId: 'monitor',
      serverID: 'panel',
      title: 'Monitor',
      rect: { x: 0, y: 0, w: 800, h: 600 },
      z: 0,
      minimized: false,
      snap: null,
      animating: false,
    },
    focused: true,
    embedded: frame.embedded,
    theme: 'dark',
    showing: true,
    startDrag() {},
    toggleMaximize() {},
  }),
}))

const TitleBar = (await import('./TitleBar.svelte')).default

/** The close, minimize and maximize buttons of this title bar. */
const lights = (body: string) => body.match(/class="light /g)?.length ?? 0

describe('TitleBar', () => {
  it('leaves the lights to the launcher when it is a frame', () => {
    frame.embedded = true
    const { body } = render(TitleBar)
    expect(body).not.toContain('class="lights')
    expect(lights(body)).toBe(0)
    // The help button is the applet's own, so it stays.
    expect(body).toContain('class="help')
  })

  it('draws all three lights in a window of its own', () => {
    frame.embedded = false
    const { body } = render(TitleBar)
    expect(body).toContain('class="lights')
    expect(lights(body)).toBe(3)
    expect(body).toContain('class="help')
  })
})
