import { t } from '../lib/i18n'
import type { Transfer } from '../lib/stores/transfers.svelte'
import { toUserError } from './errors'

/**
 * The banner above the applet. `info` is a note about the host; `error` is a
 * refusal the user asked for and did not get, so it carries the danger tone
 * instead of reading as body text.
 */
export interface PanelNotice {
  tone: 'info' | 'error'
  message: string
}

export const infoNotice = (message: string): PanelNotice => ({ tone: 'info', message })

/**
 * An upload that failed is a refusal — the host would not write the file — and
 * the panel only ever learns the reason here, so it becomes an error notice.
 * Downloads and copies are reported in the Transfers applet and stay silent.
 */
export function failureNotice(job: Transfer): PanelNotice | null {
  if (job.kind !== 'upload' || job.state !== 'failed') return null
  return { tone: 'error', message: job.error || t.transfers.uploadFailed(job.name) }
}

/**
 * The host would not do what the person asked, and it said why. The panel's one
 * word for that is a refusal: the same danger tone the upload banner wears, so a
 * save that did not happen is never drawn in the colour of one that did.
 */
export const refusalNotice = (error: unknown): PanelNotice => ({
  tone: 'error',
  message: toUserError(error).message,
})
