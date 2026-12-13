import { t } from '../lib/i18n'
import { toUserError as desktopError, type UserError } from '../lib/api/errors.js'

export type { ErrorCode, UserError } from '../lib/api/errors.js'

const refusals = new Map<string, { code: UserError['code']; message?: string }>([
  ['already_exists', { code: 'FS_EXISTS' }],
  ['not_found', { code: 'NOT_FOUND' }],
  ['permission_denied', { code: 'FS_PERMISSION_DENIED' }],
  ['version_conflict', { code: 'FS_CHANGED' }],
  [
    'limit_exceeded',
    { code: 'FS_TOO_LARGE', message: 'This action exceeded a Server Panel limit.' },
  ],
  ['disconnected', { code: 'CONN_NOT_CONNECTED' }],
  [
    'policy_denied',
    {
      code: 'PLATFORM_UNSUPPORTED',
      message: 'nocx blocked this action. See the notification in nocx for details.',
    },
  ],
  [
    'unsupported_operation',
    { code: 'PLATFORM_UNSUPPORTED', message: 'This action is unavailable in the Server Panel.' },
  ],
  [
    'helper_unavailable',
    { code: 'CONN_UNREACHABLE', message: 'The nocx helper is unavailable on this host.' },
  ],
  ['utility_unavailable', { code: 'CMD_MISSING' }],
  ['cancelled', { code: 'INTERNAL', message: 'The action was cancelled.' }],
  ['operation_failed', { code: 'CMD_FAILED', message: 'The host could not complete this action.' }],
  [
    'output_truncated',
    {
      code: 'INTERNAL',
      message: 'The host returned more output than the Server Panel can display.',
    },
  ],
])

export function toUserError(error: unknown): UserError {
  if (
    typeof error === 'object' &&
    error !== null &&
    'code' in error &&
    typeof error.code === 'string'
  ) {
    if (error.code === 'delete_permission_denied') {
      return { code: 'CMD_FAILED', message: t.errors.FS_PERMISSION_DENIED, detail: error.code }
    }
    if (error.code === 'search_stopped') {
      return { code: 'INTERNAL', message: t.files.searchStopped, detail: error.code }
    }
    const refusal = refusals.get(error.code)
    if (refusal) {
      const { code, message, detail } = desktopError({ ...error, code: refusal.code })
      return { code, message: refusal.message ?? message, detail }
    }
  }
  return desktopError(error)
}
