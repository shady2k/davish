import { describe, expect, it } from 'vitest'

import { lang, t } from '../i18n'
import { transportTruncated, transportUnsupported } from '../i18n/panel'
import { statusText, streamFailureStatus } from './panel'

describe('statusText', () => {
  it('says a named transport cause in the catalogue', () => {
    expect(statusText('transport-unsupported')).toBe(transportUnsupported[lang])
    expect(statusText('transport-truncated')).toBe(transportTruncated[lang])
  })

  it('uses the catalogue sentence of a coded failure', () => {
    expect(statusText('PANEL_POLICY_DENIED')).toBe(t.errors.PANEL_POLICY_DENIED)
    expect(statusText('CONN_NOT_CONNECTED')).toBe(t.errors.CONN_NOT_CONNECTED)
    expect(statusText('PANEL_POLICY_DENIED')).not.toContain('PANEL_POLICY_DENIED')
  })

  it('says nothing for a cause nobody named, so the applet uses its own hint', () => {
    expect(statusText(undefined)).toBeUndefined()
    expect(statusText('')).toBeUndefined()
    expect(statusText('collector output ended')).toBeUndefined()
    expect(statusText('read script output: transport operation unsupported')).toBeUndefined()
    // A name that only looks like a code is not one.
    expect(statusText('toString')).toBeUndefined()
  })
})

describe('streamFailureStatus', () => {
  it('shows the reader the failure’s sentence, not the report’s detail', () => {
    const status = streamFailureStatus({
      code: 'INTERNAL',
      message: 'panel stream failed: connection reset by peer',
    })
    expect(status.state).toBe('error')
    expect(status.message).toBe(t.errors.INTERNAL)
    expect(status.message).not.toContain('connection reset')
  })
})
