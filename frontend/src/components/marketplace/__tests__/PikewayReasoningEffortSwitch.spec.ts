import { expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import PikewayReasoningEffortSwitch from '../PikewayReasoningEffortSwitch.vue'

// PikewayReasoningEffortSwitch.spec.ts verifies final effort selection and neutral maximum overrides.
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

it('selects effective effort factors and honors neutral max over the legacy scalar', async () => {
  const wrapper = mount(PikewayReasoningEffortSwitch, {
    props: {
      pricing: {
        pricing_mode: 'token',
        price_status: 'priced',
        max_reasoning_effort_multiplier: 3,
        reasoning_effort_multipliers: { none: 0.5, high: 2, max: 1 },
      },
    },
  })
  const choices = wrapper.findAll('button')
  expect(choices.map((button) => button.text())).toEqual([
    'marketplace.pricingDefaultEffort',
    'none',
    'high',
    'marketplace.pricingMaxEffort',
  ])
  await choices[2]!.trigger('click')
  expect(wrapper.emitted('update')!.at(-1)).toEqual([2])
  await choices[3]!.trigger('click')
  expect(wrapper.emitted('update')!.at(-1)).toEqual([1])
  await choices[1]!.trigger('click')
  expect(wrapper.emitted('update')!.at(-1)).toEqual([0.5])
  wrapper.unmount()
})
