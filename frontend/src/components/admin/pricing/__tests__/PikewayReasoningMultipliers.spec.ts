import { expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import PikewayReasoningMultipliers from '../PikewayReasoningMultipliers.vue'
import { createDefaultTimePricingForm, type PricingFormEntry } from '../types'

// PikewayReasoningMultipliers.spec.ts verifies copied effort edits and legacy maximum retirement.
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

it('edits individual efforts and retires the legacy maximum only on max edits', async () => {
  const entry: PricingFormEntry = {
    models: [],
    billing_mode: 'token',
    price_multiplier: null,
    fast_mode_multiplier: null,
    max_reasoning_effort_multiplier: 3,
    reasoning_effort_multipliers: { high: 2 },
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_read_price: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: createDefaultTimePricingForm(),
  }
  const wrapper = mount(PikewayReasoningMultipliers, {
    props: { entry, maxPlaceholder: 'default 3' },
  })
  await wrapper.get('[data-testid="reasoning-multiplier-high"]').setValue('2.5')
  expect(wrapper.emitted('update')!.at(-1)![0]).toMatchObject({
    max_reasoning_effort_multiplier: 3,
    reasoning_effort_multipliers: { high: '2.5' },
  })
  expect(entry.reasoning_effort_multipliers).toEqual({ high: 2 })
  await wrapper.get('[data-testid="max-reasoning-effort-multiplier"]').setValue('1')
  expect(wrapper.emitted('update')!.at(-1)![0]).toMatchObject({
    max_reasoning_effort_multiplier: null,
    reasoning_effort_multipliers: { high: 2, max: '1' },
  })
  wrapper.unmount()
})
