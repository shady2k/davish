import { expect, it } from 'vitest'
import { t } from '../lib/i18n'
import type { Transfer } from '../lib/stores/transfers.svelte'
import { failureNotice, infoNotice } from './notice'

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
