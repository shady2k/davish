// What the panel knows about an upload of its own, and the applet cannot say:
// the bytes reach the host before the host has written anything, so a count of
// bytes sent is not a count of a file written. The panel's strip reads this
// (Panel.svelte); the applet's own transfer line keeps the rest.
export type UploadPhase = 'queued' | 'sending' | 'awaiting'

export interface PanelUpload {
  id: string
  name: string
  /** Where it is going, for the reader: the file's path on the host. */
  dst: string
  done: number
  total: number
  phase: UploadPhase
}

/** 0 to 100 for the strip's bar. */
export function uploadPercent(u: PanelUpload): number {
  if (u.phase === 'queued') return 0
  if (u.phase === 'awaiting') return 100
  return u.total > 0 ? Math.min(100, Math.round((u.done / u.total) * 100)) : 0
}

class Uploads {
  /** Oldest first. */
  list = $state<PanelUpload[]>([])

  /** Planned: in the queue, nothing has left the panel. */
  begin(job: { id: string; name: string; dst: string }) {
    this.list.push({
      id: job.id,
      name: job.name,
      dst: job.dst,
      done: 0,
      total: 0,
      phase: 'queued',
    })
  }

  /** On its way: how many bytes of how many have gone to the host. */
  advance(id: string, done: number, total: number) {
    const u = this.#find(id)
    if (!u) return
    u.phase = 'sending'
    u.done = done
    u.total = total
  }

  /** Every byte is sent and the host has not said it wrote the file yet. */
  waiting(id: string) {
    const u = this.#find(id)
    if (!u) return
    u.phase = 'awaiting'
    u.done = u.total
  }

  /** Over, landed or not: the notice and the file list say the rest. */
  end(id: string) {
    this.list = this.list.filter((u) => u.id !== id)
  }

  #find(id: string) {
    return this.list.find((u) => u.id === id)
  }
}

export const uploads = new Uploads()
