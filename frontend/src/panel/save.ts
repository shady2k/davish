import { infoNotice, refusalNotice, type PanelNotice } from './notice'

/** What one save left the editor with: the version it now holds, and its line. */
export interface SaveOutcome {
  version: string
  notice: PanelNotice
}

/**
 * Runs one save of the open file and turns the host's answer into the editor's
 * one line. FilesSave refuses a write whose version moved under the editor
 * (version_conflict), and that refusal is the notice an upload's refusal is —
 * an error, not the word a save that happened wears.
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
    const saved = await write()
    return { version: saved.version, notice: infoNotice('Saved') }
  } catch (error) {
    return { version, notice: refusalNotice(error) }
  }
}
