import type { Snippet } from '../apps/snippets/snippets'
import type { SnippetDraft } from '../lib/stores/snippets.svelte.js'
import { showUnavailable } from './runtime'

interface LibraryRecord {
  id: string
  title: string
  body: string
}

let parentOrigin = ''
let nextRequest = 0

function libraryRequest<T>(type: string, fields: object = {}): Promise<T> {
  const request = ++nextRequest
  const opaque = new URL(parentOrigin).origin === 'null'
  const targetOrigin = opaque ? '*' : parentOrigin
  return new Promise((resolve, reject) => {
    const controller = new AbortController()
    const timeout = window.setTimeout(() => {
      controller.abort()
      reject(new Error('nocx did not respond to the Saved commands request.'))
    }, 5000)
    window.addEventListener(
      'message',
      (event: MessageEvent) => {
        if (
          event.source !== window.parent ||
          (event.origin !== parentOrigin && !(opaque && event.origin === 'null'))
        )
          return
        const reply = event.data as {
          type?: string
          request?: number
          value?: T
          failed?: boolean
        } | null
        if (reply?.type !== 'davish.panel.snippets-result' || reply.request !== request) return
        window.clearTimeout(timeout)
        controller.abort()
        if (reply.failed || reply.value === undefined) {
          reject(new Error('nocx could not complete the Saved commands request.'))
        } else {
          resolve(reply.value)
        }
      },
      { signal: controller.signal },
    )
    window.parent.postMessage({ type, request, ...fields }, targetOrigin)
  })
}

function describeUnsupportedChange() {
  showUnavailable('Use the Saved commands library in nocx to add or remove a command.')
}

// This is only the applet's display state. nocx owns every durable record.
export const snippets = new (class {
  list = $state<Snippet[]>([])
  draft = $state<SnippetDraft | null>(null)
  add = describeUnsupportedChange
  remove = describeUnsupportedChange

  update(id: string, edit: Omit<Snippet, 'id'>) {
    const { name: title, command: body } = edit
    void libraryRequest<LibraryRecord>('davish.panel.snippets-update', { id, title, body })
      .then((saved) => {
        this.list = this.list.map((record) =>
          record.id === saved.id ? { ...record, name: saved.title, command: saved.body } : record,
        )
      })
      .catch((error: unknown) => showUnavailable(String(error)))
  }
})()

export async function loadSnippets(origin: string) {
  parentOrigin = origin
  const { snippets: rows } = await libraryRequest<{ snippets: LibraryRecord[] }>(
    'davish.panel.snippets-list',
  )
  snippets.list = rows.map(({ id, title, body }) => ({
    id,
    name: title,
    command: body,
    serverID: '',
  }))
}
