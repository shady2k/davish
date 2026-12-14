import { expect, it } from 'vitest'
import { t } from '../lib/i18n'
import { toUserError } from './errors'

it.each([
  [
    'policy_denied',
    'PLATFORM_UNSUPPORTED',
    'nocx blocked this action. See the notification in nocx for details.',
  ],
  ['disconnected', 'CONN_NOT_CONNECTED', t.errors.CONN_NOT_CONNECTED],
  ['not_found', 'NOT_FOUND'],
  ['permission_denied', 'FS_PERMISSION_DENIED'],
  ['already_exists', 'FS_EXISTS'],
  ['version_conflict', 'FS_CHANGED'],
  ['limit_exceeded', 'FS_TOO_LARGE'],
  ['unsupported_operation', 'PLATFORM_UNSUPPORTED'],
  ['helper_unavailable', 'CONN_UNREACHABLE'],
  ['utility_unavailable', 'CMD_MISSING'],
  ['cancelled', 'INTERNAL'],
  ['operation_failed', 'CMD_FAILED'],
  ['output_truncated', 'INTERNAL'],
])('renders the wire refusal %s', (wire: string, code: string, message?: string) => {
  const result = toUserError({ code: wire, message: wire })
  expect(result.code).toBe(code)
  expect(result.detail).toBe(wire)
  expect(result.message).not.toBe(wire)
  expect(result.message).not.toBe(t.errors.INTERNAL)
  if (message) expect(result.message).toBe(message)
})

it('renders removal permission refusal as an inline error rather than requesting sudo', () => {
  expect(toUserError({ code: 'delete_permission_denied' })).toMatchObject({
    code: 'CMD_FAILED',
    message: t.errors.FS_PERMISSION_DENIED,
  })
})
