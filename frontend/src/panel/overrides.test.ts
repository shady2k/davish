// @ts-expect-error This Node-only test reads the source CSS. The renderer tsconfig has no Node types.
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import entry from './main.ts?raw'

const overrides: string = readFileSync(new URL('./overrides.css', import.meta.url), 'utf8')

it('loads the panel overrides after the shared stylesheets and the palette', () => {
  const palette = entry.indexOf("import './theme.css'")
  const scoped = entry.indexOf("import './overrides.css'")
  expect(palette).toBeGreaterThanOrEqual(0)
  expect(scoped).toBeGreaterThan(palette)
})

it('scopes every override to the one applet it is about', () => {
  const rules = overrides.replace(/\/\*[\s\S]*?\*\//g, '').match(/[^{}]+\{/g) ?? []
  expect(rules.length).toBeGreaterThan(0)
  const unscoped = rules
    .flatMap((rule) => rule.replace('{', '').split(','))
    .map((selector) => selector.trim())
    .filter((selector) => !/^html\[data-panel-module='[a-z]+'\]/.test(selector))
  expect(unscoped).toEqual([])
})
