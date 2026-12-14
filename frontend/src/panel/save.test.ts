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
    version: 'v1',
    notice: { tone: 'error', message: t.errors.FS_CHANGED },
  })
})

it('keeps the version the editor holds when the write did not happen', async () => {
  // A version taken from a refusal would make the next save overwrite whatever
  // moved the file under it.
  const refused = await saveFile(() => Promise.reject({ code: 'version_conflict' }), 'v1')
  expect(refused.version).toBe('v1')
})

it('says a save that happened in the quiet tone and keeps the new version', async () => {
  const saved = await saveFile(() => Promise.resolve({ version: 'v2' }), 'v1')
  expect(saved).toEqual({ version: 'v2', notice: { tone: 'info', message: 'Saved' } })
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
