<script lang="ts">
  import type { ComponentProps } from 'svelte'
  import View from '../apps/monitor/GpuView.svelte'

  let props: ComponentProps<typeof View> = $props()
</script>

<View {...props} />
{#if props.serverID === 'local' && !props.data.latest.gpus.length}
  <p role="status">GPU processes are unavailable for the local host.</p>
{/if}
