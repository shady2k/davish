import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import './lib/styles/fonts.css'
import './lib/styles/tokens.css'
import './lib/styles/reset.css'
import './lib/styles/glass.css'
import './lib/styles/controls.css'

import { mount } from 'svelte'

import type { Unit } from './lib/api/services'
import { lang, loadLang, t } from './lib/i18n'
import { systemdUnavailable } from './lib/i18n/panel'

async function read<T>(path: string): Promise<T> {
  const response = await fetch(path, { credentials: 'omit' })
  if (!response.ok) throw (await response.json()) as unknown
  return (await response.json()) as T
}

const target = document.getElementById('app')
if (!target) throw new Error('missing #app')

await loadLang()
document.documentElement.lang = lang
document.documentElement.dir = lang === 'ar' ? 'rtl' : 'ltr'

try {
  const { host, module } = await read<{ host: string; module: string }>('./api/panel')
  const { getApp, loadApp } = await import('./apps/registry')
  const app = getApp(module)
  if (!app) throw new Error('module unavailable')
  const [{ default: Panel }, component] = await Promise.all([
    import('./Panel.svelte'),
    loadApp(app),
  ])
  document.title = app.label
  mount(Panel, {
    target,
    props: {
      app,
      component,
      embedded: {
        host,
        systemdUnavailable: systemdUnavailable[lang],
        listServices: () => read<Unit[]>('./api/services'),
      },
    },
  })
} catch {
  target.textContent = t.errors.INTERNAL
}
