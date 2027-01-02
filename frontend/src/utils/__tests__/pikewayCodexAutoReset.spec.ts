// pikewayCodexAutoReset.spec.ts verifies reading and writing the automatic Codex limit reset.

import { describe, expect, it } from 'vitest'
import {
  applyCodexAutoReset,
  isCodexAutoResetValid,
  readCodexAutoReset,
} from '../pikewayCodexAutoReset'

describe('pikewayCodexAutoReset', () => {
  const provider = (extra = {}) => ({ platform: 'openai', type: 'oauth', extra })

  it('starts with the weekly limit only', () => {
    const rule = readCodexAutoReset()
    expect(rule).toEqual({
      enabled: false,
      use5h: false,
      use7d: true,
      beforeExpiry: false,
      percent5h: 100,
      percent7d: 100,
    })
  })

  it('leaves the payload alone when nothing changed or the account is another kind', () => {
    const payload = {}
    applyCodexAutoReset(payload, provider(), readCodexAutoReset())
    const rule = { ...readCodexAutoReset(), enabled: true }
    applyCodexAutoReset(payload, { ...provider(), type: 'apikey' }, rule)
    expect(payload).toEqual({})
  })

  it('writes a changed rule next to the other settings and reads it back', () => {
    const payload: { extra?: Record<string, unknown> } = { extra: { kept: 1 } }
    const rule = { ...readCodexAutoReset(), enabled: true, beforeExpiry: true, percent7d: 95 }
    applyCodexAutoReset(payload, provider(), rule)
    expect(payload.extra).toEqual({
      kept: 1,
      auto_reset_credit_enabled: true,
      auto_reset_credit_5h_disabled: true,
      auto_reset_credit_7d_disabled: false,
      pikeway_auto_reset_credit_before_expiry: true,
      auto_reset_credit_5h_threshold: 1,
      auto_reset_credit_7d_threshold: 0.95,
    })
    expect(readCodexAutoReset(payload.extra)).toEqual(rule)
  })

  it('needs a limit and a percentage while switched on', () => {
    const rule = { ...readCodexAutoReset(), enabled: true }
    expect(isCodexAutoResetValid(rule)).toBe(true)
    expect(isCodexAutoResetValid({ ...rule, use7d: false })).toBe(false)
    expect(isCodexAutoResetValid({ ...rule, use7d: false, beforeExpiry: true })).toBe(true)
    expect(isCodexAutoResetValid({ ...rule, percent7d: 0 })).toBe(false)
    expect(isCodexAutoResetValid({ ...rule, enabled: false, use7d: false })).toBe(true)
  })
})
