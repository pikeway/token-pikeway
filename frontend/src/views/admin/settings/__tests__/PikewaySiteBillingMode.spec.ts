// PikewaySiteBillingMode.spec.ts verifies two-switch editing and atomic request serialization.
import { mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import PikewaySiteBillingMode from '../PikewaySiteBillingMode.vue'
import { createSettingsForm } from '../settingsState'
import { buildFeaturesSettingsPayload } from '../featuresSettingsPayload'

vi.mock('vue-i18n', async (original) => ({
  ...(await original<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

describe('Pikeway site-mode settings', () => {
  it('updates both draft switches and submits the normalized pair', async () => {
    const form = createSettingsForm()
    const wrapper = mount(PikewaySiteBillingMode, { props: { form } })
    const buttons = wrapper.findAll('[role="radio"]')
    await buttons[2].trigger('click')
    expect(form.subscription_enabled).toBe(true)
    expect(form.payment_balance_disabled).toBe(true)
    expect(buildFeaturesSettingsPayload(form, [], 128)).toMatchObject({
      subscription_enabled: true,
      payment_balance_disabled: true,
    })
    await buttons[1].trigger('click')
    expect(form.subscription_enabled).toBe(false)
    expect(form.payment_balance_disabled).toBe(false)
    await buttons[0].trigger('click')
    expect(form.subscription_enabled).toBe(true)
    expect(form.payment_balance_disabled).toBe(false)
    wrapper.unmount()
  })

  it('presents the unsupported closed pair as recharge-only without mutating on load', () => {
    const form = reactive({ subscription_enabled: false, payment_balance_disabled: true })
    const wrapper = mount(PikewaySiteBillingMode, { props: { form } })
    expect(wrapper.findAll('[role="radio"]')[1].attributes('aria-checked')).toBe('true')
    expect(form.payment_balance_disabled).toBe(true)
    const draft = createSettingsForm()
    Object.assign(draft, form)
    expect(buildFeaturesSettingsPayload(draft, [], 128)).toMatchObject({
      subscription_enabled: false,
      payment_balance_disabled: false,
    })
    wrapper.unmount()
  })
})
