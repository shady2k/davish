import { type RemovePlan } from '../lib/api/files.js'
import { binding } from './bindings'

export * from '../lib/api/files.js'

interface PanelRemovePlan extends RemovePlan {
  version: string
}

export const filesPlanRemove = (serverID: string, path: string) =>
  binding<PanelRemovePlan>('FilesPlanRemove', serverID, path)

export const filesRemove = (serverID: string, plan: RemovePlan) =>
  binding<void>('FilesRemove', serverID, plan.path, (plan as PanelRemovePlan).version)
