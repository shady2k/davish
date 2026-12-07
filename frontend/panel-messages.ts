// Generate the labels for the server-rendered Services panel from the same
// catalogs the desktop uses. This module runs in Vite, not in the browser.
import type { Plugin } from 'vite'

import ar from './src/lib/i18n/ar'
import de from './src/lib/i18n/de'
import en from './src/lib/i18n/en'
import es from './src/lib/i18n/es'
import fr from './src/lib/i18n/fr'
import ko from './src/lib/i18n/ko'
import vi from './src/lib/i18n/vi'
import zh from './src/lib/i18n/zh'

export function panelMessages(): Plugin {
  return {
    name: 'davish-panel-messages',
    apply: 'build',
    generateBundle() {
      const messages = Object.entries({ ar, de, en, es, fr, ko, vi, zh }).map(([lang, t]) => [
        lang,
        {
          title: t.apps.services,
          empty: t.services.noMatch,
          states: t.services.states,
          unavailable: t.services.offline,
          toolMissing: t.widgets.services.missing,
          failed: t.errors.INTERNAL,
        },
      ])
      this.emitFile({
        type: 'asset',
        fileName: 'panel-messages.json',
        source: JSON.stringify(Object.fromEntries(messages)),
      })
    },
  }
}
