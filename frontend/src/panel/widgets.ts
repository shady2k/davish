import { showUnavailable } from './runtime'

export { reservedFor } from '../lib/widgets/actions.js'

export function addWidget(): boolean {
  showUnavailable(
    'The Server Panel shows host metrics. Widget layout belongs to the Davish desktop.',
  )
  return false
}
