// @ts-expect-error This Node-only test reads the source CSS. The renderer tsconfig has no Node types.
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import { getApp } from '../apps/registry'
import entry from './main.ts?raw'

const tokens: string = readFileSync(new URL('../lib/styles/tokens.css', import.meta.url), 'utf8')
const palette: string = readFileSync(new URL('./theme.css', import.meta.url), 'utf8')
const panel: string = readFileSync(new URL('./Panel.svelte', import.meta.url), 'utf8')

/** The panel's light palette, but only on an applet the registry calls dark. */
const LIGHT_DARK_APPLET = ":root[data-theme='light'] [data-panel-applet-theme='dark']"

/** Every rule of a stylesheet, with the selector that opens it. */
function rules(css: string): { selector: string; body: string }[] {
  return [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((rule) => ({
    selector: (rule[1] ?? '').replace(/\/\*[\s\S]*?\*\//g, '').trim(),
    body: rule[2] ?? '',
  }))
}

const light = rules(palette).filter((rule) => rule.selector.includes("[data-theme='light']"))

it('loads the embedded light palette after the shared tokens', () => {
  const tokensImport = entry.indexOf("import '../lib/styles/tokens.css'")
  expect(tokensImport).toBeGreaterThanOrEqual(0)
  expect(entry.indexOf("import './theme.css'")).toBeGreaterThan(tokensImport)

  const block = light.find((rule) => rule.selector === LIGHT_DARK_APPLET)?.body
  expect(block).toBeDefined()
  expect(block).toContain('--fg-on-dark: var(--fg);')
  expect(block).toContain('--fg-on-dark-muted: var(--fg-muted);')
  expect(block).toContain('--tab-active-dark: var(--tab-active-light);')
  expect(block).toContain('--tab-hover-dark: var(--row-hover);')
  expect(block).toContain('--divider-dark: var(--divider);')
  expect(block).toContain('--ok-on-dark: var(--ok);')
  expect(block).toContain('--warn-on-dark: var(--warn);')
  expect(block).toContain('--danger-on-dark: var(--danger);')
  expect(block).toContain('--term-path: var(--accent);')
  expect(block).toContain('--term-scrollbar: var(--scrollbar);')
  expect(block).toContain('--term-scrollbar-hover: var(--scrollbar-hover);')
  expect(tokens).toContain('--fg-on-dark: #e7e9ee;')
  expect(palette).not.toContain("[data-theme='dark']")
})

it('never resolves the on-dark palette to the light one for a light applet', () => {
  // A widget preview is dark in both themes and takes its text from the on-dark
  // palette. Remapped to the body palette, its numbers are drawn in the colour
  // of the card behind them — and so are its captions, which is why the token
  // name is matched whole: --fg-on-dark-muted is remapped by the same bug.
  const remapped = light.flatMap((rule) =>
    [...rule.body.matchAll(/(--[a-z-]+-on-dark(?:-[a-z-]+)*)\s*:/g)].map((token) => ({
      token: token[1] ?? '',
      selector: rule.selector,
    })),
  )
  expect(remapped.map((declaration) => declaration.token)).toContain('--fg-on-dark-muted')
  expect(remapped.filter((declaration) => declaration.selector !== LIGHT_DARK_APPLET)).toEqual([])
})

it('scopes the palette to the applet the frame is actually showing', () => {
  // The frame mounts another applet over the open one without reloading: Logs
  // over Docker, the Viewer over Files. A scope published once at start-up from
  // the module the frame was opened with leaves those drawn with the body
  // palette on their dark surface, which is the same defect backwards.
  const wrappers = panel.split(/<div\s+class="applet"/).slice(1)
  expect(wrappers.length).toBeGreaterThanOrEqual(5)

  const scoped = wrappers.map((wrapper) => {
    const open = wrapper.slice(0, wrapper.indexOf('>'))
    const host = /<(LogsApp|ViewerApp|TransfersApp|Applet|Empty)\b/.exec(wrapper)
    return {
      host: host?.[1] ?? '',
      expression: /data-panel-applet-theme=\{([^}]*)\}/.exec(open)?.[1] ?? '',
    }
  })

  expect(scoped.filter((wrapper) => wrapper.host === 'LogsApp')).toEqual([
    { host: 'LogsApp', expression: "themeOf('logs')" },
  ])
  expect(scoped.filter((wrapper) => wrapper.host === 'ViewerApp')).toEqual([
    { host: 'ViewerApp', expression: "themeOf('viewer')" },
  ])
  // And the registry the expression reads is what makes them dark.
  expect(getApp('logs')?.theme).toBe('dark')
  expect(getApp('viewer')?.theme).toBe('dark')
  // The applet the panel was opened with follows its own declaration.
  expect(scoped.filter((wrapper) => wrapper.host === 'Applet')).toEqual([
    { host: 'Applet', expression: 'app.theme' },
  ])
  expect(scoped.filter((wrapper) => wrapper.expression === '')).toEqual([])
})
