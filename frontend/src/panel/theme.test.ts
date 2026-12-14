// @ts-expect-error This Node-only test reads the source CSS. The renderer tsconfig has no Node types.
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import entry from './main.ts?raw'

const tokens: string = readFileSync(new URL('../lib/styles/tokens.css', import.meta.url), 'utf8')
const palette: string = readFileSync(new URL('./theme.css', import.meta.url), 'utf8')

/** The panel's light palette, but only where main.ts declares a dark applet. */
const LIGHT_DARK_APPLET = ":root[data-theme='light'][data-panel-applet-theme='dark']"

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

it('tells main.ts which applet theme the light palette is scoped to', () => {
  // The scope above is dead naming unless the frame publishes it: the applet's
  // own declared theme, read from the registry, not a list of modules in CSS.
  expect(entry).toContain('dataset.panelAppletTheme = app.theme')
})

it('never resolves the on-dark palette to the light one for a light applet', () => {
  // A widget preview is dark in both themes and takes its text from the on-dark
  // palette. Remapped to the body palette, its numbers are drawn in the colour
  // of the card behind them, which is the defect this scope exists to stop.
  const remapped = light.flatMap((rule) =>
    [...rule.body.matchAll(/(--[a-z-]+-on-dark)\s*:/g)].map((token) => ({
      token: token[1] ?? '',
      selector: rule.selector,
    })),
  )
  expect(remapped.length).toBeGreaterThan(0)
  expect(remapped.filter((declaration) => declaration.selector !== LIGHT_DARK_APPLET)).toEqual([])
})
