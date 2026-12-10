<script lang="ts">
  import { untrack, type Component } from 'svelte'
  import type { Readable } from 'svelte/store'

  import Empty from './lib/ui/Empty.svelte'
  import type { AppDef, AppProps, EmbeddedHost } from './apps/types'
  import { setWindowContext } from './lib/wm/context'
  import { getApp, loadApp } from './apps/registry'
  import Banners from './lib/shell/Banners.svelte'
  import { servers } from './lib/stores/servers.svelte'
  import Window from './lib/wm/Window.svelte'
  import { wm } from './lib/wm/windowManager.svelte'
  import type { WindowState } from './lib/wm/windowManager.svelte'

  let {
    app,
    component: Module,
    embedded,
    theme,
    unavailable,
  }: {
    app: AppDef
    component?: Component<AppProps>
    unavailable?: string
    embedded: EmbeddedHost
    theme: Readable<AppDef['theme'] | undefined>
  } = $props()

  const activeTheme = $derived($theme ?? app.theme)

  const win = untrack((): WindowState => ({
    id: 'panel',
    appId: app.id,
    serverID: 'panel',
    title: app.label,
    rect: { x: 0, y: 0, ...app.size },
    z: 0,
    minimized: false,
    snap: null,
    animating: false,
  }))

  let width = $state(0)
  let height = $state(0)
  $effect(() => {
    wm.area = { x: 0, y: 0, w: width, h: height }
  })
  untrack(() => servers.bindPanelHost(win.serverID, embedded.host))
  wm.allowApp(
    (id, serverID) =>
      app.id === 'files' && (id === 'editor' || id === 'viewer') && serverID === win.serverID,
  )

  setWindowContext({
    win,
    get focused() {
      return !wm.focused(win.serverID)
    },
    showing: true,
    get theme() {
      return activeTheme
    },
    embedded: true,
    startDrag: () => {},
    toggleMaximize: () => {},
  })
</script>

<main
  bind:clientWidth={width}
  bind:clientHeight={height}
  class={activeTheme === 'dark' ? 'glass-dark' : 'glass glass-strong'}
>
  {#if Module}
    <Module {win} {embedded} />
  {:else if unavailable}
    <Empty icon={app.icon} title={app.label} hint={unavailable} />
  {/if}
  {#each wm.windows as child (child.id)}
    {@const childApp = getApp(child.appId)}
    {#if childApp}
      {#await loadApp(childApp) then Child}
        <Window win={child} theme={activeTheme} focused={wm.focused(win.serverID)?.id === child.id}>
          <Child win={child} {embedded} />
        </Window>
      {/await}
    {/if}
  {/each}
  <Banners />
</main>

<style>
  main {
    position: fixed;
    inset: 0;
    display: flex;
    flex-direction: column;
  }
</style>
