<script lang="ts">
  import type { ComponentProps } from 'svelte'
  import View from '../apps/monitor/MachineInfo.svelte'

  let props: ComponentProps<typeof View> = $props()
</script>

{#if props.serverID === 'local'}
  <p role="status">System information is unavailable for the local host.</p>
{:else}
  <View {...props} />
{/if}
