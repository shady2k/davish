import { emit } from './runtime'

export function openFileInViewer(serverID: string, path: string) {
  emit('panel:view', { serverID, path })
}
