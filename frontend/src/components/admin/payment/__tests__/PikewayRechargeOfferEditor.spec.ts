import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import PikewayRechargeOfferEditor from '../PikewayRechargeOfferEditor.vue'
import en from '@/i18n/locales/en'

// PikewayRechargeOfferEditor.spec.ts verifies editable invalid tiers and campaign mode controls.
describe('PikewayRechargeOfferEditor', () => {
  it('reports invalid discount tiers while retaining the draft for correction', () => {
    const wrapper = mount(PikewayRechargeOfferEditor, {
      props: {
        modelValue: [{ min_amount: 0, bonus_percent: 100 }],
        mode: 'discount',
        notice: '',
        currency: 'CNY',
      },
      global: {
        plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
        stubs: { Select: true },
      },
    })
    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    expect((wrapper.findAll('input')[1].element as HTMLInputElement).value).toBe('100')
  })
  it('emits exact decimal edits and explicit empty tiers', async () => {
    const wrapper = mount(PikewayRechargeOfferEditor, {
      props: {
        modelValue: [{ min_amount: 10, bonus_percent: 5 }],
        mode: 'bonus',
        notice: '',
        currency: 'CNY',
      },
      global: {
        plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
        stubs: { Select: true },
      },
    })
    await wrapper.findAll('input')[1].setValue('12.34')
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([
      [{ min_amount: 10, bonus_percent: 12.34 }],
    ])
    await wrapper.find('button').trigger('click')
    expect(wrapper.emitted('update:modelValue')?.[1]).toEqual([[]])
  })
})
