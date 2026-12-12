import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import './lib/styles/fonts.css'
import './lib/styles/tokens.css'
import './lib/styles/reset.css'
import './lib/styles/glass.css'
import './lib/styles/controls.css'

import { mount } from 'svelte'
import { get, writable } from 'svelte/store'

import { installPanelBindings } from './lib/api/panel'
import { lang, loadLang, t } from './lib/i18n'
import { desktopActionUnavailable, ollamaUnavailable, systemdUnavailable } from './lib/i18n/panel'
import { launcherTheme, type PanelTheme } from './panelTheme'

async function read<T>(path: string): Promise<T> {
  const response = await fetch(path, { credentials: 'omit' })
  if (!response.ok) throw (await response.json()) as unknown
  return (await response.json()) as T
}

const target = document.getElementById('app')
if (!target) throw new Error('missing #app')

interface Bootstrap {
  host: string
  module: string
  parentOrigin: string
  theme?: PanelTheme
  unavailable?: keyof typeof unavailableText
}

// A module the launcher cannot offer keeps its applet unloaded and says why.
const unavailableText = {
  'ollama-dial': ollamaUnavailable,
  'widgets-desktop': desktopActionUnavailable,
} as const

const theme = writable<PanelTheme | undefined>()
theme.subscribe((next) => {
  if (next) document.documentElement.dataset.theme = next
})
const bootstrap = read<Bootstrap>('./api/panel')
window.addEventListener('message', (event) => {
  if (event.source !== window.parent) return
  void bootstrap.then(
    ({ parentOrigin }) => {
      const nextTheme = launcherTheme(event, window.parent, parentOrigin)
      if (nextTheme) theme.set(nextTheme)
    },
    () => {},
  )
})
// Keep the applets' own context menus. Suppress only the browser's frame menu.
window.addEventListener('contextmenu', (event) => event.preventDefault(), { capture: true })

try {
  const { host, module, parentOrigin, theme: initialTheme, unavailable } = await bootstrap
  if (initialTheme) theme.set(initialTheme)
  await loadLang()
  document.documentElement.lang = lang
  document.documentElement.dir = lang === 'ar' ? 'rtl' : 'ltr'
  installPanelBindings()
  const { getApp, loadApp } = await import('./apps/registry')
  const app = getApp(module)
  if (!app) throw new Error('module unavailable')
  if (!get(theme)) theme.set(app.theme)
  const [{ default: Panel }, component] = await Promise.all([
    import('./Panel.svelte'),
    unavailable ? Promise.resolve(undefined) : loadApp(app),
  ])
  document.title = app.label
  mount(Panel, {
    target,
    props: {
      app,
      component,
      theme,
      unavailable: unavailable ? unavailableText[unavailable][lang] : undefined,
      embedded: {
        host,
        parentOrigin,
        systemdUnavailable: systemdUnavailable[lang],
      },
    },
  })
} catch {
  target.textContent = t.errors.INTERNAL
}
