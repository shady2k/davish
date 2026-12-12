type Listener = (...values: unknown[]) => void
const listeners = new Map<string, Set<Listener>>()

export function EventsOn(name: string, listener: Listener) {
  const callbacks = listeners.get(name) ?? new Set<Listener>()
  callbacks.add(listener)
  listeners.set(name, callbacks)
  return () => {
    callbacks.delete(listener)
    if (!callbacks.size) listeners.delete(name)
  }
}

export function emit(name: string, value: unknown) {
  listeners.get(name)?.forEach((listener) => listener(value))
}

export const ClipboardGetText = () => navigator.clipboard.readText()
export const ClipboardSetText = (text: string) => navigator.clipboard.writeText(text)
export const WindowIsMaximised = () => Promise.resolve(false)
export const WindowSetBackgroundColour = () => {}
export const WindowMinimise = () => {}
export const WindowToggleMaximise = () => {}
export const Quit = () => {}

export function BrowserOpenURL() {
  showUnavailable('Open links in nocx outside the Server Panel.')
}

export function showUnavailable(message: string) {
  emit('panel:notice', message)
}
