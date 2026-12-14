import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import '../lib/styles/fonts.css'
import '../lib/styles/tokens.css'
import '../lib/styles/reset.css'
import '../lib/styles/glass.css'
import '../lib/styles/controls.css'
import './theme.css'
import './overrides.css'

import { mount } from 'svelte'
import { installBindings, serverView, type Bootstrap } from './bindings'
import { configureTransfers } from './transfer'

const target = document.getElementById('app')
if (!target) throw new Error('Missing panel root')

try {
  const response = await fetch('./api/panel', { credentials: 'omit' })
  if (!response.ok) throw new Error('Panel bootstrap failed.')
  const boot = (await response.json()) as Bootstrap
  document.documentElement.dataset.theme = boot.theme
  // Which applet is mounted, for the rules in overrides.css that are about one
  // of them; the value outlives a theme change, the module does not change.
  document.documentElement.dataset.panelModule = boot.module
  window.addEventListener('message', (event) => {
    if (event.source !== window.parent || event.origin !== boot.parentOrigin) return
    const message = event.data as { type?: unknown; theme?: unknown } | null
    if (message?.type !== 'davish.panel.theme') return
    if (message.theme === 'dark' || message.theme === 'light') {
      document.documentElement.dataset.theme = message.theme
    }
  })
  window.addEventListener('contextmenu', (event) => event.preventDefault())
  installBindings(boot)
  configureTransfers(boot.parentOrigin)
  const i18n = await import('../lib/i18n')
  await i18n.loadLang()
  document.documentElement.lang = i18n.lang
  document.documentElement.dir = i18n.lang === 'ar' ? 'rtl' : 'ltr'
  const [{ servers }, { getApp, loadApp }, { default: Panel }] = await Promise.all([
    import('../lib/stores/servers.svelte'),
    import('../apps/registry'),
    import('./Panel.svelte'),
  ])
  const app = getApp(boot.module)
  if (!app) throw new Error('This applet is unavailable.')
  // The theme the applet was written for, for theme.css: an applet the desktop
  // draws on dark glass is painted on the panel's light surface here, and its
  // "on dark" tokens follow the body palette; a light applet's own dark surfaces
  // keep them.
  document.documentElement.dataset.panelAppletTheme = app.theme
  servers.list = [serverView(boot)]
  servers.activeId = boot.serverID
  servers.ready = true
  let reason =
    app.id === 'ollama' && boot.hostKind === 'ssh'
      ? 'Direct connections to remote Ollama are unavailable in the Server Panel.'
      : undefined
  if (app.id === 'snippets') {
    try {
      const { loadSnippets } = await import('./snippets.svelte')
      await loadSnippets(boot.parentOrigin)
    } catch (error) {
      reason = error instanceof Error ? error.message : 'Could not open the Saved commands library.'
    }
  }
  const component = reason ? undefined : await loadApp(app)
  mount(Panel, { target, props: { app, component, boot, reason } })
} catch (error) {
  target.setAttribute('role', 'status')
  target.textContent = error instanceof Error ? error.message : 'Server Panel could not start.'
}
