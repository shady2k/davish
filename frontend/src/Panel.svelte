<script lang="ts">
  import { untrack, type Component } from 'svelte'
  import type { Readable } from 'svelte/store'

  import Empty from './lib/ui/Empty.svelte'
  import type { AppDef, AppProps, EmbeddedHost } from './apps/types'
  import { setWindowContext } from './lib/wm/context'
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

  setWindowContext({
    win,
    focused: true,
    showing: true,
    get theme() {
      return activeTheme
    },
    embedded: true,
    startDrag: () => {},
    toggleMaximize: () => {},
  })
</script>

<main class={activeTheme === 'dark' ? 'glass-dark' : 'glass glass-strong'}>
  {#if Module}
    <Module {win} {embedded} />
  {:else if unavailable}
    <Empty icon={app.icon} title={app.label} hint={unavailable} />
  {/if}
</main>

<style>
  main {
    position: fixed;
    inset: 0;
    display: flex;
    flex-direction: column;
  }
</style>
