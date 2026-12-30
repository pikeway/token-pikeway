import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import PikewayResponseModel from './PikewayResponseModel.vue'
import PikewayResponseModelToggle from './PikewayResponseModelToggle.vue'
import { defaultRoutingPolicy } from '@/components/admin/group/routingPolicy'

// PikewayResponseModel.spec.ts verifies final-model rendering, private defaults,
// unrelated policy preservation and bilingual component copy.

describe('Pikeway response model display', () => {
  it.each([undefined, null, '', 'public-model', 'actual-response'])(
    'renders only a distinct final model: %s',
    (response) => {
      const wrapper = mount(PikewayResponseModel, {
        props: { model: 'public-model', responseModel: response },
        global: { plugins: [createI18n({ legacy: false, locale: 'en' })] },
      })
      const model = wrapper.find('[data-testid="response-model"]')
      expect(model.exists()).toBe(response === 'actual-response')
      if (model.exists()) {
        expect(model.text()).toContain('actual-response')
        expect(model.attributes('title')).toBe('Actual response model')
      }
      wrapper.unmount()
    },
  )

  it('uses Chinese display copy', () => {
    const wrapper = mount(PikewayResponseModel, {
      props: { model: 'public', responseModel: 'actual' },
      global: { plugins: [createI18n({ legacy: false, locale: 'zh-Hans' })] },
    })
    expect(wrapper.get('[data-testid="response-model"]').attributes('title')).toBe('实际响应模型')
    wrapper.unmount()
  })

  it('opts in without mutating unrelated settings', async () => {
    const policy = {
      ...defaultRoutingPolicy(),
      features_config: { web_search_emulation: { anthropic: true } },
    }
    const wrapper = mount(PikewayResponseModelToggle, {
      props: { modelValue: policy, idPrefix: 'test' },
      global: { plugins: [createI18n({ legacy: false, locale: 'en' })] },
    })
    const selector = '[data-setting="expose_response_model"]'
    expect(wrapper.get(selector).attributes('aria-checked')).toBe('false')
    await wrapper.get(selector).trigger('click')
    const updated = wrapper.emitted('update:modelValue')?.[0]?.[0]
    expect(updated).toMatchObject({
      features_config: {
        expose_response_model: true,
        web_search_emulation: { anthropic: true },
      },
    })
    expect(policy.features_config).toEqual({ web_search_emulation: { anthropic: true } })
    wrapper.unmount()
  })
})
