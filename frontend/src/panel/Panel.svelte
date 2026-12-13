<script lang="ts">
  import { t } from '../lib/i18n'
  import Empty from '../lib/ui/Empty.svelte'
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
  import { EventsOn } from './runtime'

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

  let notice = $state('')
  let collectorUnavailable = $state('')
  let following = $state(false)
  let viewing = $state(false)
  let showingTransfers = $state(false)
  let edit = $state<{ serverID: string; path: string; line?: number } | undefined>()
  onMount(() => {
    const stopTransfers = transfers.init(
      () => {},
      (job) => {
        if (job.kind === 'upload' && job.state === 'failed') {
          notice = job.error || t.transfers.uploadFailed(job.name)
        }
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
    const stopNotice = EventsOn('panel:notice', (value) => (notice = String(value)))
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
    <div class="notice" role="status">
      {notice} <button onclick={() => (notice = '')}>Dismiss</button>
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
    padding: 8px 12px;
    border-bottom: 1px solid var(--divider);
  }
</style>
