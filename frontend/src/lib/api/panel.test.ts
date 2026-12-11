import { describe, expect, it } from 'vitest'

import { lang } from '../i18n'
import { transportTruncated, transportUnsupported } from '../i18n/panel'
import { statusText } from './panel'

describe('statusText', () => {
  it('says a typed cause in the catalogue, not in the bridge’s Go text', () => {
    const go = 'read script output: transport operation unsupported'
    const shown = statusText('transport-unsupported', go)
    expect(shown).toBe(transportUnsupported[lang])
    expect(shown).not.toContain('transport operation')
    expect(statusText('transport-truncated', 'transport output exceeds limit')).toBe(
      transportTruncated[lang],
    )
  })

  it('keeps a message no cause explains', () => {
    expect(statusText(undefined, 'collector produced no readings')).toBe(
      'collector produced no readings',
    )
    expect(statusText('something-new', 'raw text')).toBe('raw text')
  })
})
