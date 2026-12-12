<script lang="ts">
  import type { ComponentProps } from 'svelte'
  import View from '../apps/monitor/ProcessesView.svelte'

  let props: ComponentProps<typeof View> = $props()
</script>

{#if props.serverID === 'local'}
  <p role="status">Processes are unavailable for the local host.</p>
{:else}
  <View {...props} />
{/if}
