import { panelBinding } from './panel'

export type PanelDownloadOutcome = 'saved' | 'cancelled' | 'failed'

export async function savePanelDownload(
  path: string,
  parentOrigin: string,
  signal: AbortSignal,
): Promise<PanelDownloadOutcome> {
  const { ticket } = await panelBinding<{ ticket: string }>('FilesDownload', path)
  if (signal.aborted) return 'cancelled'
  return new Promise((resolve) => {
    function finish(outcome: PanelDownloadOutcome) {
      window.removeEventListener('message', receive)
      signal.removeEventListener('abort', abort)
      resolve(outcome)
    }

    function abort() {
      finish('cancelled')
    }

    function receive(event: MessageEvent) {
      const data: unknown = event.data
      if (
        event.source !== window.parent ||
        (event.origin !== parentOrigin &&
          (event.origin !== 'null' || new URL(parentOrigin).origin !== 'null')) ||
        typeof data !== 'object' ||
        data === null ||
        !('type' in data) ||
        data.type !== 'davish.panel.download-result' ||
        !('outcome' in data)
      )
        return

      if (data.outcome === 'saved' || data.outcome === 'cancelled' || data.outcome === 'failed') {
        finish(data.outcome)
      }
    }

    window.addEventListener('message', receive)
    signal.addEventListener('abort', abort, { once: true })
    // Wails' custom scheme is an opaque web origin. The recipient is still the
    // one parent window, and the ticket also requires its coordinator identity.
    const target = new URL(parentOrigin).origin === 'null' ? '*' : parentOrigin
    window.parent.postMessage({ type: 'davish.panel.save-download', ticket }, target)
  })
}
