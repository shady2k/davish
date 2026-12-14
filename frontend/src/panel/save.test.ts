// @ts-expect-error This Node-only test reads the component it guards. The renderer tsconfig has no Node types.
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'
import { t } from '../lib/i18n'
import { saveFile } from './save'

const editor: string = readFileSync(new URL('./Editor.svelte', import.meta.url), 'utf8')

it('draws a save the host refused as the refusal it is', async () => {
  // FilesSave answers a version that moved with version_conflict, which
  // errors.ts already reads as FS_CHANGED.
  const refused = await saveFile(
    () => Promise.reject({ code: 'version_conflict', message: 'version_conflict' }),
    'v1',
  )
  expect(refused).toEqual({
    saved: false,
    version: 'v1',
    notice: { tone: 'error', message: t.errors.FS_CHANGED },
  })
})

it('says the write did not happen, and keeps the version the editor holds', async () => {
  // A version taken from a refusal would make the next save overwrite whatever
  // moved the file under it, and an outcome that claimed success would let the
  // editor draw a file as saved that the host never wrote.
  const refused = await saveFile(() => Promise.reject({ code: 'version_conflict' }), 'v1')
  expect(refused.saved).toBe(false)
  expect(refused.version).toBe('v1')
})

it('says a save that happened in the quiet tone and keeps the new version', async () => {
  const saved = await saveFile(() => Promise.resolve({ version: 'v2' }), 'v1')
  expect(saved).toEqual({
    saved: true,
    version: 'v2',
    notice: { tone: 'info', message: 'Saved' },
  })
})

it('is the line the editor draws, from the notice saveFile returns', () => {
  // The applet cannot be mounted in this suite, so the seam is checked where it
  // is written: the state a save moves comes from saveFile, and the line it
  // draws is the panel's notice — not a status paragraph of the editor's own,
  // which is what the Design review found accepted in Upload and not here.
  expect(editor).toContain('saveFile(')
  expect(editor).toContain('notice = result.notice')
  expect(editor).toContain('<Notice {notice} />')
  expect(editor).not.toContain('role="status"')
})

it('keeps the edits unsaved when the host refused the write', () => {
  // `dirty` is what disables Save and enables Back to Files: cleared on a
  // refusal, the person is offered the way out of an applet whose buffer was
  // never written, and cannot save it again.
  expect(editor).toContain('if (result.saved) dirty = read() !== current')
})
