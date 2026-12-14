import { render } from 'svelte/server'
import { expect, it } from 'vitest'
import { t } from '../lib/i18n'
import type { Transfer } from '../lib/stores/transfers.svelte'
import Notice from './Notice.svelte'
import { failureNotice, infoNotice, refusalNotice } from './notice'

function job(over: Partial<Transfer>): Transfer {
  return {
    id: 'u1',
    kind: 'upload',
    serverID: 'alpha',
    name: 'notes.txt',
    src: '/home/dev/notes.txt',
    dst: '/srv/notes.txt',
    dir: false,
    done: 0,
    total: 0,
    bps: 0,
    state: 'running',
    ...over,
  }
}

it('raises a refused upload as an error, not as a note', () => {
  expect(failureNotice(job({ state: 'failed', error: t.errors.FS_CHANGED }))).toEqual({
    tone: 'error',
    message: t.errors.FS_CHANGED,
  })
})

it('names an upload that failed without a reason', () => {
  expect(failureNotice(job({ state: 'failed', name: 'backup.tar.gz' }))).toEqual({
    tone: 'error',
    message: t.transfers.uploadFailed('backup.tar.gz'),
  })
})

it.each(['running', 'done', 'canceled'] as const)(
  'says nothing about an upload that is %s',
  (state) => {
    expect(failureNotice(job({ state }))).toBeNull()
  },
)

it('says nothing about a failed download or copy', () => {
  expect(failureNotice(job({ kind: 'download', state: 'failed', error: 'broken pipe' }))).toBeNull()
  expect(failureNotice(job({ kind: 'copy', state: 'failed', error: 'broken pipe' }))).toBeNull()
})

it('keeps a note about the host as information', () => {
  expect(infoNotice('Open links in nocx outside the Server Panel.')).toEqual({
    tone: 'info',
    message: 'Open links in nocx outside the Server Panel.',
  })
})

it('raises a refused save as an error, not as the status a save wears', () => {
  // FilesSave answers a version that moved with version_conflict, which
  // errors.ts already reads as FS_CHANGED.
  const notice = refusalNotice({ code: 'version_conflict', message: 'version_conflict' })
  expect(notice).toEqual({ tone: 'error', message: t.errors.FS_CHANGED })
})

it('keeps the word a save that happened wears quiet', () => {
  expect(infoNotice('Saved')).toEqual({ tone: 'info', message: 'Saved' })
})

/**
 * What the panel draws for a notice, rendered where the applet cannot be
 * mounted: the tone is the whole difference between a refusal and a note, and
 * the editor's line is the only thing it says about a save.
 */
const refusal = () => refusalNotice({ code: 'version_conflict', message: 'version_conflict' })

it('announces a refused save as an alert in the danger tone', () => {
  const { body } = render(Notice, { props: { notice: refusal() } })

  expect(body).toMatch(/role="alert"/)
  expect(body).toMatch(/class="[^"]*\berror\b/)
  expect(body).toContain(t.errors.FS_CHANGED)
})

it('keeps a save that happened as the quiet status line', () => {
  const { body } = render(Notice, { props: { notice: infoNotice('Saved') } })

  expect(body).toMatch(/role="status"/)
  expect(body).not.toMatch(/role="alert"/)
  expect(body).not.toMatch(/class="[^"]*\berror\b/)
  expect(body).toContain('Saved')
})

it('offers Dismiss only where the caller can put the notice away', () => {
  expect(render(Notice, { props: { notice: infoNotice('A note') } }).body).not.toContain('Dismiss')
  expect(
    render(Notice, { props: { notice: infoNotice('A note'), dismiss: () => {} } }).body,
  ).toContain('Dismiss')
})
