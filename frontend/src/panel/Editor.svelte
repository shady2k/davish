<script lang="ts">
  import { onMount } from 'svelte'
  import CodeEditor from '../apps/editor/CodeEditor.svelte'
  import { detectLanguage } from '../apps/editor/languages'
  import { decodeBase64, encodeBase64 } from '../lib/api/base64'
  import { binding } from './bindings'
  import Notice from './Notice.svelte'
  import { refusalNotice, type PanelNotice } from './notice'
  import { saveFile } from './save'

  let {
    serverID,
    path,
    line,
    close,
  }: {
    serverID: string
    path: string
    line?: number
    close: () => void
  } = $props()
  let doc = $state<string>()
  let version = $state('')
  let notice = $state<PanelNotice | null>(null)
  let busy = $state(false)
  let dirty = $state(false)
  let read = () => doc ?? ''

  onMount(() => {
    void binding<{ version: string; data: string }>('FilesRead', serverID, path)
      .then((file) => {
        doc = new TextDecoder('utf-8', { fatal: true }).decode(decodeBase64(file.data))
        version = file.version
      })
      .catch((error: unknown) => {
        notice = refusalNotice(error)
      })
  })

  async function save() {
    if (busy || !version || !dirty) return
    const current = read()
    busy = true
    notice = null
    try {
      // A refused write leaves the editor exactly as it was: the version it
      // opened, and the edits still unsaved. Clearing `dirty` on a refusal
      // disables Save and enables Back to Files, so the person can walk out of
      // an applet whose buffer was never written.
      const result = await saveFile(
        () =>
          binding<{ version: string }>(
            'FilesSave',
            serverID,
            path,
            encodeBase64(new TextEncoder().encode(current)),
            { version },
          ),
        version,
      )
      version = result.version
      if (result.saved) dirty = read() !== current
      notice = result.notice
    } finally {
      busy = false
    }
  }
</script>

<header>
  <button disabled={busy || dirty} onclick={close}>Back to Files</button>
  {#if dirty}
    <button disabled={busy} onclick={close}>Discard edits</button>
  {/if}
  <span>{path}</span>
  <button disabled={busy || !dirty} onclick={() => void save()}>Save</button>
</header>
{#if notice}
  <Notice {notice} />
{/if}
{#if doc !== undefined}
  <div class="editor">
    <CodeEditor
      {doc}
      {line}
      language={detectLanguage(path)}
      onchange={({ text, edited }) => {
        read = text
        if (edited) dirty = true
      }}
    />
  </div>
{/if}

<style>
  header {
    padding: 8px var(--panel-gutter);
    display: flex;
    align-items: center;
    gap: 8px;
  }
  header span {
    overflow-wrap: anywhere;
    flex: 1;
  }
  .editor {
    flex: 1;
    min-height: 0;
  }
</style>
