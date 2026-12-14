<script lang="ts">
  import type { Snippet } from 'svelte'

  // The applets build their title row for the desktop window's title bar, which
  // the panel does not have: the applet renders into the panel's own frame, so
  // the row is a plain toolbar. It keeps the desktop's height, row and divider,
  // and takes its left inset from the panel's content axis instead of the
  // window's padding, which no window applies here.
  let { children, bare = false }: { children?: Snippet; bare?: boolean } = $props()
</script>

{#if children}
  <div class="panel-toolbar" class:bare>{@render children()}</div>
{/if}

<style>
  .panel-toolbar {
    height: var(--window-titlebar-h);
    flex-shrink: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 var(--panel-gutter);
    border-bottom: 1px solid var(--divider-soft);
  }
  .panel-toolbar.bare {
    border-bottom: 0;
  }
  /* An applet puts its title here, and Logs puts the path it follows in it: one
     line, giving way to the row's actions instead of pushing them out of the
     frame. Only what the applet does not already say about a title. */
  .panel-toolbar :global(.title) {
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
</style>
