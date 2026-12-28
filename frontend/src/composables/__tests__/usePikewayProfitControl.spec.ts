import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useProfitControl } from '../usePikewayProfitControl'

// usePikewayProfitControl.spec.ts covers the percentages and when the rule is saved.

const { getRules, setRule } = vi.hoisted(() => ({ getRules: vi.fn(), setRule: vi.fn() }))
vi.mock('@/api/pikewayProfitControl', () => ({
  getProfitControlRules: getRules,
  setProfitControlRule: setRule,
}))

describe('useProfitControl', () => {
  const control = useProfitControl()
  beforeEach(() => {
    vi.clearAllMocks()
    getRules.mockResolvedValue({ '7': { enabled: true, min_margin: 0.29, safety_buffer: 0.05 } })
  })

  it('shows percentages and saves only a changed rule', async () => {
    await control.open(7)
    expect(control.draft).toMatchObject({ enabled: true, margin: 29, buffer: 5, ready: true })
    await control.save(7)
    expect(setRule).not.toHaveBeenCalled()
    control.draft.margin = 12.5
    await control.save(7)
    expect(setRule).toHaveBeenCalledWith(7, {
      enabled: true,
      min_margin: 0.125,
      safety_buffer: 0.05,
    })
  })

  it('starts a new group without a rule', async () => {
    await control.open()
    expect(control.draft).toMatchObject({ enabled: false, margin: 0, buffer: 0, ready: true })
    await control.save(9)
    expect(setRule).not.toHaveBeenCalled()
  })

  it('never overwrites a rule it could not load', async () => {
    getRules.mockRejectedValue(new Error('x'))
    await control.open(7)
    expect(control.draft).toMatchObject({ ready: false, failed: true })
    control.draft.enabled = !control.draft.enabled
    await control.save(7)
    expect(setRule).not.toHaveBeenCalled()
  })

  it('rejects a rule that leaves nothing for the provider', async () => {
    await control.open(7)
    control.draft.margin = 60
    control.draft.buffer = 40
    expect(control.isValid()).toBe(false)
    control.draft.buffer = 39.99
    expect(control.isValid()).toBe(true)
  })
})
