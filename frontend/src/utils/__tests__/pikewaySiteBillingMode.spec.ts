// pikewaySiteBillingMode.spec.ts verifies compatibility defaults and supported editor switch pairs.
import { describe, expect, it } from 'vitest'
import {
  billingModeToSettings,
  resolveSiteBillingMode,
  SITE_BILLING_MODES,
} from '../pikewaySiteBillingMode'

describe('site billing mode', () => {
  it('keeps older snapshots in the combined mode', () => {
    expect(resolveSiteBillingMode(undefined)).toBe('recharge_and_subscription')
    expect(resolveSiteBillingMode(null)).toBe('recharge_and_subscription')
    expect(resolveSiteBillingMode({})).toBe('recharge_and_subscription')
  })

  it.each(SITE_BILLING_MODES)('round trips the supported %s choice', (mode) => {
    expect(resolveSiteBillingMode(billingModeToSettings(mode))).toBe(mode)
  })

  it('normalizes the closed pair to a supported recharge-only editor choice', () => {
    const mode = resolveSiteBillingMode({
      subscription_enabled: false,
      payment_balance_disabled: true,
    })
    expect(mode).toBe('recharge_only')
    expect(billingModeToSettings(mode)).toEqual({
      subscription_enabled: false,
      payment_balance_disabled: false,
    })
  })
})
