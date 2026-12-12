<script lang="ts">
  import type { ComponentProps } from 'svelte'
  import View from '../apps/monitor/GpuProcesses.svelte'

  let props: ComponentProps<typeof View> = $props()
</script>

{#if props.serverID === 'local'}
  <p role="status">GPU processes are unavailable for the local host.</p>
{:else}
  <View {...props} />
{/if}
