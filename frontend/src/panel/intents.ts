export * from '../lib/wm/intents.svelte.js'

import { emit, showUnavailable } from './runtime'

export function openTerminalAt() {
  showUnavailable('Use the terminal in nocx. The Server Panel cannot open a second terminal.')
}

export function focusTerminal() {
  openTerminalAt()
}

export function typeOwnCommand() {
  openTerminalAt()
}

export function openFileInEditor(serverID: string, path: string, line?: number, asRoot?: boolean) {
  if (asRoot) {
    showUnavailable('The Server Panel cannot open an editor as root.')
    return
  }
  emit('panel:edit', { serverID, path, line })
}

import type { LogSource } from '../lib/api/logs'

export function openLogs(serverID: string, source: LogSource) {
  emit('panel:logs', { serverID, source })
}

export function openTransfers(serverID: string) {
  emit('panel:transfers', serverID)
}
