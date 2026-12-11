// The port and tunnel calls, or demo data in the plain browser preview.
import { portsList, portsProbe, tunnelList, tunnelStart, tunnelStop } from '../../lib/api/ports'
import { hasHostBindings } from '../../lib/api/runtime'
import { mockList, mockProbe, mockStart, mockStop, mockTunnels } from './mock'

const inPanel = import.meta.env.MODE === 'panel'
const forwardingUnavailable = () =>
  Promise.reject({
    code: 'PLATFORM_UNSUPPORTED',
    message: 'Port forwarding requires a dedicated SSH channel unavailable in the panel.',
  })

export const backend = hasHostBindings
  ? {
      list: portsList,
      probe: portsProbe,
      start: inPanel ? forwardingUnavailable : tunnelStart,
      stop: inPanel ? forwardingUnavailable : tunnelStop,
      tunnels: inPanel ? async () => [] : tunnelList,
    }
  : {
      list: (_serverID: string) => mockList(),
      probe: mockProbe,
      start: mockStart,
      stop: mockStop,
      tunnels: mockTunnels,
    }
