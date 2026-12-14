<script lang="ts">
  import Icon from '../lib/ui/Icon.svelte'
  import type { PanelNotice } from './notice'

  let {
    notice,
    dismiss,
  }: {
    notice: PanelNotice
    /** Given, the notice can be put away by hand; left out, it clears itself. */
    dismiss?: () => void
  } = $props()
</script>

<!-- The panel says one thing at a time under the applet header. A note is body
     text on the divider; a refusal is an error — the surface tint, the danger
     border and the warning icon carry the tone in both themes, so an upload or
     a save that did not happen is never drawn like one that did. -->
<div
  class="notice"
  class:error={notice.tone === 'error'}
  role={notice.tone === 'error' ? 'alert' : 'status'}
>
  <Icon name={notice.tone === 'error' ? 'warning' : 'info'} size={14} strokeWidth={2.2} />
  <span>{notice.message}</span>
  {#if dismiss}
    <button onclick={dismiss}>Dismiss</button>
  {/if}
</div>

<style>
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
</style>
