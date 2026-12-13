import { readFileSync } from 'node:fs'
import { URL } from 'node:url'
import assert from 'node:assert/strict'
import { it } from 'node:test'

it('loads the embedded palette after the shared tokens', () => {
  const entry = readFileSync(new URL('./main.ts', import.meta.url), 'utf8')
  const tokensImport = entry.indexOf("import '../lib/styles/tokens.css'")
  assert.ok(tokensImport >= 0)
  assert.ok(entry.indexOf("import './theme.css'") > tokensImport)
  const palette = readFileSync(new URL('./theme.css', import.meta.url), 'utf8')
  const tokens = readFileSync(new URL('../lib/styles/tokens.css', import.meta.url), 'utf8')
  const light = palette.match(/:root\[data-theme='light'\]\s*\{([^}]+)\}/)?.[1] ?? ''
  assert.ok(light.includes('--fg-on-dark: var(--fg);'))
  assert.ok(light.includes('--fg-on-dark-muted: var(--fg-muted);'))
  assert.ok(light.includes('--tab-active-dark: var(--tab-active-light);'))
  assert.ok(tokens.includes('--fg-on-dark: #e7e9ee;'))
  assert.ok(!palette.includes("[data-theme='dark']"))
})
