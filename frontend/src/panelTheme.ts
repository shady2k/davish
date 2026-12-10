export type PanelTheme = 'light' | 'dark'

/** Launcher messages may change the frame's palette. */
export function launcherTheme(
  event: MessageEvent<unknown>,
  parent: Window,
  parentOrigin: string,
): PanelTheme | undefined {
  if (event.source !== parent) return
  // Desktop webviews may serialize their custom-scheme origin as opaque.
  if (
    event.origin !== parentOrigin &&
    (event.origin !== 'null' || new URL(parentOrigin).origin !== 'null')
  ) {
    return
  }
  const data = event.data
  if (typeof data !== 'object' || data === null || !('type' in data) || !('theme' in data)) return
  if (data.type === 'davish-panel.theme' && (data.theme === 'light' || data.theme === 'dark')) {
    return data.theme
  }
}
