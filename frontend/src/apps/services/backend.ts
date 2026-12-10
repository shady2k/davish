// The service calls, or demo data in the plain browser preview.
import { panelBinding } from '../../lib/api/panel'
import { hasRuntime } from '../../lib/api/runtime'
import {
  servicesAct,
  servicesJournal,
  servicesList,
  servicesPlan,
  servicesPlanRemove,
  servicesRemove,
  servicesStatus,
} from '../../lib/api/services'
import {
  mockAct,
  mockJournal,
  mockList,
  mockPlan,
  mockPlanRemove,
  mockRemove,
  mockStatus,
} from './mock'

const standalone = hasRuntime
  ? {
      list: servicesList,
      status: servicesStatus,
      journal: servicesJournal,
      plan: servicesPlan,
      act: servicesAct,
      planRemove: servicesPlanRemove,
      remove: servicesRemove,
    }
  : {
      list: (_serverID: string) => mockList(),
      status: (_serverID: string, unit: string) => mockStatus(unit),
      journal: (_serverID: string, unit: string) => mockJournal(unit),
      plan: mockPlan,
      act: (_serverID: string, unit: string, action: Parameters<typeof mockAct>[1]) =>
        mockAct(unit, action),
      planRemove: (_serverID: string, unit: string) => mockPlanRemove(unit),
      remove: (_serverID: string, unit: string, _command: string) => mockRemove(unit),
    }

export const backend: typeof standalone =
  import.meta.env.MODE === 'panel'
    ? {
        list: () => panelBinding('ServicesList'),
        status: (_serverID, unit) => panelBinding('ServicesStatus', unit),
        journal: (_serverID, unit) => panelBinding('ServicesJournal', unit),
        plan: (unit, action) => panelBinding('ServicesPlan', unit, action),
        act: (_serverID, unit, action) => panelBinding('ServicesAct', unit, action),
        planRemove: (_serverID, unit) => panelBinding('ServicesPlanRemove', unit),
        remove: (_serverID, unit, command) => panelBinding('ServicesRemove', unit, command),
      }
    : standalone
