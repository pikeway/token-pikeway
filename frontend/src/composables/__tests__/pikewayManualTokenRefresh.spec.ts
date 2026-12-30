// pikewayManualTokenRefresh.spec.ts checks the per-provider advisory window.
import { describe, expect, it } from 'vitest'
import { createPikewayRefreshReminder } from '../pikewayManualTokenRefresh'

describe('Pikeway manual refresh reminder', () => {
  it('warns only for the same provider within one minute and never blocks', () => {
    let now = 1000
    const remind = createPikewayRefreshReminder(() => now)
    expect(remind(1)).toBe(false)
    now += 1
    expect(remind(2)).toBe(false)
    now += 59_998
    expect(remind(1)).toBe(true)
    now += 60_000
    expect(remind(1)).toBe(false)
    now -= 100
    expect(remind(1)).toBe(false)
  })
})
