import { describe, expect, it } from 'vitest'
import { getProviderExpiryTimestamp } from '../providerExpiry'

// providerExpiry.spec.ts checks the calendar arithmetic of the expiry presets, in
// particular months that do not have the current day.
describe('getProviderExpiryTimestamp', () => {
  it.each([
    [1, '2026-01-31T12:34:56', '2026-02-28T12:34:00'],
    [12, '2028-02-29T08:00:00', '2029-02-28T08:00:00'],
    [1, '2026-12-15T23:59:00', '2027-01-15T23:59:00'],
  ])('adds %i months to %s', (months, now, expected) => {
    expect(getProviderExpiryTimestamp(months, new Date(now))).toBe(
      new Date(expected).getTime() / 1000,
    )
  })
})
