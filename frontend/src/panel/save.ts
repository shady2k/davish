import { infoNotice, refusalNotice, type PanelNotice } from './notice'

/**
 * What one save left the editor with: whether the host took the write, the
 * version the editor now holds, and the line to draw.
 */
export interface SaveOutcome {
  /** False when the host refused the write, so the edits are still unsaved. */
  saved: boolean
  version: string
  notice: PanelNotice
}

/**
 * Runs one save of the open file and turns the host's answer into the editor's
 * one line. FilesSave refuses a write whose version moved under the editor
 * (version_conflict), and that refusal is the notice an upload's refusal is —
 * an error, not the word a save that happened wears.
 *
 * The outcome says whether the write happened, because the caller's bookkeeping
 * depends on it: a refusal keeps the version the editor opened and the edits
 * unsaved. Neither can be inferred from the notice's tone, and a caller that
 * guessed would either overwrite what moved the file or let the person walk out
 * of the applet with their edits still only in the buffer.
 *
 * It lives here rather than in the component because this is the part of the
 * editor a test can reach: the applet needs a DOM to mount, and the transition
 * from the host's answer to the tone is what keeps the two apart.
 */
export async function saveFile(
  write: () => Promise<{ version: string }>,
  version: string,
): Promise<SaveOutcome> {
  try {
    const written = await write()
    return { saved: true, version: written.version, notice: infoNotice('Saved') }
  } catch (error) {
    return { saved: false, version, notice: refusalNotice(error) }
  }
}
