// @ts-expect-error This Node-only test reads the source CSS. The renderer tsconfig has no Node types.
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import entry from './main.ts?raw'

const tokens: string = readFileSync(new URL('../lib/styles/tokens.css', import.meta.url), 'utf8')
const palette: string = readFileSync(new URL('./theme.css', import.meta.url), 'utf8')

it('loads the embedded light palette after the shared tokens', () => {
  const tokensImport = entry.indexOf("import '../lib/styles/tokens.css'")
  expect(tokensImport).toBeGreaterThanOrEqual(0)
  expect(entry.indexOf("import './theme.css'")).toBeGreaterThan(tokensImport)

  const light = palette.match(/:root\[data-theme='light'\]\s*\{([^}]+)\}/)?.[1]
  expect(light).toContain('--fg-on-dark: var(--fg);')
  expect(light).toContain('--fg-on-dark-muted: var(--fg-muted);')
  expect(light).toContain('--tab-active-dark: var(--tab-active-light);')
  expect(light).toContain('--tab-hover-dark: var(--row-hover);')
  expect(light).toContain('--divider-dark: var(--divider);')
  expect(light).toContain('--ok-on-dark: var(--ok);')
  expect(light).toContain('--warn-on-dark: var(--warn);')
  expect(light).toContain('--danger-on-dark: var(--danger);')
  expect(light).toContain('--term-path: var(--accent);')
  expect(light).toContain('--term-scrollbar: var(--scrollbar);')
  expect(light).toContain('--term-scrollbar-hover: var(--scrollbar-hover);')
  expect(tokens).toContain('--fg-on-dark: #e7e9ee;')
  expect(palette).not.toContain("[data-theme='dark']")
})
