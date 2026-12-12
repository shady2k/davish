<script lang="ts">
  import type { Snippet } from 'svelte'

  let { children, bare = false }: { children?: Snippet; bare?: boolean } = $props()
</script>

{#if children}
  <div class="panel-toolbar" data-bare={bare}>{@render children()}</div>
{/if}
