<script lang="ts">
  import { t } from '../lib/i18n'
  import Empty from '../lib/ui/Empty.svelte'
  import Icon from '../lib/ui/Icon.svelte'
  import { onMount, untrack, type Component } from 'svelte'
  import ViewerApp from '../apps/viewer/ViewerApp.svelte'
  import { viewerRequests } from '../apps/viewer/requests.svelte.js'
  import TransfersApp from '../apps/transfers/TransfersApp.svelte'
  import LogsApp from '../apps/logs/LogsApp.svelte'
  import type { LogSource } from '../lib/api/logs'
  import { logsRequests } from '../lib/wm/intents.svelte.js'
  import type { AppDef, AppProps } from '../apps/types'
  import { transfers } from '../lib/stores/transfers.svelte'
  import { setWindowContext } from '../lib/wm/context'
  import type { WindowState } from '../lib/wm/windowManager.svelte'
  import type { Bootstrap } from './bindings'
  import Editor from './Editor.svelte'
  import { failureNotice, infoNotice, type PanelNotice } from './notice'
  import { EventsOn } from './runtime'
  import { uploadPercent, uploads, type UploadPhase } from './uploads.svelte'

  /** How many uploads the strip names before it counts the rest. */
  const SHOWN = 2
  const PHASE: Record<UploadPhase, string> = {
    queued: 'Waiting to upload',
    sending: 'Uploading',
    awaiting: 'Waiting for confirmation',
  }

  let {
    app,
    component: Applet,
    boot,
    reason,
  }: {
    app: AppDef
    component?: Component<AppProps>
    boot: Bootstrap
    reason?: string
  } = $props()

  const win: WindowState = untrack(() => ({
    id: 'panel',
    appId: app.id,
    serverID: boot.serverID,
    title: app.label,
    rect: { x: 0, y: 0, w: app.size.w, h: app.size.h },
    z: 0,
    minimized: false,
    snap: null,
    animating: false,
  }))
  setWindowContext({
    win,
    showing: true,
    focused: true,
    get theme() {
      return document.documentElement.dataset.theme === 'light' ? 'light' : 'dark'
    },
    startDrag() {},
    toggleMaximize() {},
  })

  let notice = $state<PanelNotice | null>(null)
  let collectorUnavailable = $state('')
  let following = $state(false)
  let viewing = $state(false)
  let showingTransfers = $state(false)
  let edit = $state<{ serverID: string; path: string; line?: number } | undefined>()
  onMount(() => {
    const stopTransfers = transfers.init(
      () => {},
      (job) => {
        notice = failureNotice(job) ?? notice
      },
    )
    const stopLogs = EventsOn('panel:logs', (value) => {
      const { serverID, source } = value as { serverID: string; source: LogSource }
      if (serverID !== win.serverID) return
      logsRequests.list.push({ serverID, source })
      following = true
    })
    const stopViewer = EventsOn('panel:view', (value) => {
      const { serverID, path } = value as { serverID: string; path: string }
      if (serverID !== win.serverID) return
      viewerRequests.list.push({ serverID, path })
      viewing = true
    })
    const stopTransferView = EventsOn('panel:transfers', (serverID) => {
      if (serverID === win.serverID) showingTransfers = true
    })
    const stopNotice = EventsOn('panel:notice', (value) => (notice = infoNotice(String(value))))
    const stopCollectorUnavailable = EventsOn('panel:monitor-collector-unavailable', (message) => {
      collectorUnavailable = String(message)
    })
    const stopMetrics = EventsOn('sysmon:tick', () => {
      collectorUnavailable = ''
    })
    const stopEdit = EventsOn('panel:edit', (value) => {
      edit = value as typeof edit
    })
    return () => {
      stopNotice()
      stopCollectorUnavailable()
      stopMetrics()
      stopEdit()
      stopTransfers()
      stopTransferView()
      stopLogs()
      stopViewer()
    }
  })
</script>

<main>
  {#if notice}
    <div
      class="notice"
      class:error={notice.tone === 'error'}
      role={notice.tone === 'error' ? 'alert' : 'status'}
    >
      <Icon name={notice.tone === 'error' ? 'warning' : 'info'} size={14} strokeWidth={2.2} />
      <span>{notice.message}</span>
      <button onclick={() => (notice = null)}>Dismiss</button>
    </div>
  {/if}
  {#if Applet}
    <div
      class="applet"
      hidden={!!edit || following || viewing || showingTransfers || !!collectorUnavailable}
    >
      <Applet {win} />
    </div>
  {:else}
    <p role="status">{reason}</p>
  {/if}
  {#if collectorUnavailable}
    <div class="applet">
      <Empty icon="monitor" title={collectorUnavailable} />
    </div>
  {/if}
  {#if showingTransfers}
    <div class="applet">
      <button onclick={() => (showingTransfers = false)}>Back to Files</button>
      <TransfersApp win={{ ...win, title: t.apps.transfers }} />
    </div>
  {/if}
  {#if following}
    <div class="applet">
      <button onclick={() => (following = false)}>Back to {app.label}</button>
      <LogsApp {win} />
    </div>
  {/if}
  {#if viewing}
    <div class="applet">
      <button onclick={() => (viewing = false)}>Back to Files</button>
      <ViewerApp {win} />
    </div>
  {/if}
  {#if edit}
    {#key edit}
      <Editor {...edit} close={() => (edit = undefined)} />
    {/key}
  {/if}
  {#if uploads.list.length > 0 && !showingTransfers}
    <!-- The host has not written a file just because the panel sent every byte:
         the strip is the one place that says which of the two it is. -->
    <div class="uploads" role="status" aria-live="polite">
      {#each uploads.list.slice(0, SHOWN) as u (u.id)}
        <div class="upload" data-phase={u.phase}>
          <div class="line">
            <span class="phase">{PHASE[u.phase]}</span>
            <span class="where" title={u.dst}>{u.name} → {u.dst}</span>
            {#if u.phase === 'sending'}
              <span class="pct">{uploadPercent(u)}%</span>
            {/if}
          </div>
          <div
            class="track"
            role="progressbar"
            aria-label="{PHASE[u.phase]}: {u.name}"
            aria-valuemin="0"
            aria-valuemax="100"
            aria-valuenow={uploadPercent(u)}
          >
            <div class="fill" style:width="{uploadPercent(u)}%"></div>
          </div>
        </div>
      {/each}
      {#if uploads.list.length > SHOWN}
        <span class="more">+{uploads.list.length - SHOWN} more</span>
      {/if}
    </div>
  {/if}
</main>

<style>
  main {
    height: 100dvh;
    display: flex;
    flex-direction: column;
    color: var(--fg);
    background: var(--content-bg);
  }
  .applet {
    flex: 1;
    min-height: 0;
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }
  .applet[hidden] {
    display: none;
  }
  .notice {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
    padding: 8px 12px;
    border-bottom: 1px solid var(--divider);
    font-size: var(--text-sm);
  }
  /* A refusal is an error: the surface tint, the danger border and the warning
     icon carry the tone in both themes, so it cannot be read as body text. */
  .notice.error {
    margin: 8px 8px 0;
    padding: 10px 12px;
    border: 1px solid color-mix(in srgb, var(--danger) 45%, transparent);
    border-radius: var(--control-radius);
    background: color-mix(in srgb, var(--danger) 10%, transparent);
  }
  .notice :global(svg) {
    flex-shrink: 0;
    color: var(--accent);
  }
  .notice.error :global(svg) {
    color: var(--danger);
  }
  .notice span {
    flex: 1;
    min-width: 0;
  }
  .notice button {
    border: 0;
    background: none;
    padding: 2px 6px;
    border-radius: var(--control-radius);
    color: var(--accent);
    font-weight: 600;
  }
  .notice button:hover {
    background: var(--accent-soft);
  }
  .uploads {
    flex-shrink: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px var(--panel-gutter) 10px;
    border-top: 1px solid var(--divider);
    background: var(--content-bg);
  }
  .upload {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .line {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
    font-size: var(--text-xs);
  }
  .phase {
    flex-shrink: 0;
    font-weight: 600;
    color: var(--fg);
  }
  /* The name and the path it is going to; the tail of a long one is cut with an
     ellipsis, and the title carries it whole. */
  .where {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
    color: var(--fg-muted);
  }
  .pct {
    flex-shrink: 0;
    font-variant-numeric: tabular-nums;
    color: var(--fg-subtle);
  }
  .more {
    font-size: var(--text-xs);
    color: var(--fg-subtle);
  }
  .track {
    height: 3px;
    border-radius: 2px;
    background: var(--fill-soft);
    overflow: hidden;
  }
  .fill {
    height: 100%;
    border-radius: inherit;
    background: var(--accent);
    transition: width var(--dur) var(--ease-out);
  }
  /* The bytes are sent; the file is not written yet. A full bar would say the
     opposite, so the bar keeps a pending colour until the host answers. */
  .upload[data-phase='awaiting'] .fill {
    background: var(--fg-subtle);
  }
  .upload[data-phase='queued'] .fill {
    background: var(--fill-track);
  }
  @media (prefers-reduced-motion: reduce) {
    .fill {
      transition: none;
    }
  }
</style>
