import { describe, expect, it } from 'vitest'
import { applyAccountRpm, normalizeAccountRpm } from '../pikewayAccountRpm'

// pikewayAccountRpm.spec.ts covers the input rules and the update payload of the RPM limit.

describe('pikewayAccountRpm', () => {
  it('normalizes input', () => {
    expect(normalizeAccountRpm('10')).toBe(10)
    expect(normalizeAccountRpm('')).toBeNull()
    expect(normalizeAccountRpm('-3')).toBeNull()
    expect(normalizeAccountRpm('99999')).toBe(10000)
  })

  it('keeps the other stored extra values when updating', () => {
    const provider = {
      platform: 'antigravity',
      type: 'oauth',
      base_rpm: 10,
      extra: { a: 1, base_rpm: 10 },
    }
    const payload = (extra?: Record<string, unknown>) => ({ extra })
    const unchanged = payload()
    applyAccountRpm(unchanged, provider, 10)
    expect(unchanged.extra).toBeUndefined()

    const changed = payload()
    applyAccountRpm(changed, provider, 20)
    expect(changed.extra).toEqual({ a: 1, base_rpm: 20 })

    const removed = payload({ b: 2, base_rpm: 10 })
    applyAccountRpm(removed, provider, null)
    expect(removed.extra).toEqual({ b: 2 })
  })

  it('leaves Claude OAuth to its own section', () => {
    const payload: { extra?: Record<string, unknown> } = {}
    applyAccountRpm(payload, { platform: 'anthropic', type: 'oauth' }, 10)
    expect(payload.extra).toBeUndefined()
  })
})
