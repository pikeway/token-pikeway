import { describe, expect, it } from 'vitest'
import { reactive, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createRiskControlDraft } from '../configDraft'
import { usePikewayEngineDraft } from '../pikewayEngineDraft'
import PikewayRiskExceptions from '../PikewayRiskExceptions.vue'
import en from '@/i18n/locales/en/pikewayRiskExceptions'
import zh from '@/i18n/locales/zh/pikewayRiskExceptions'
import type { ContentModerationConfig } from '@/api/admin/riskControl'

/** pikewayRiskExceptions.spec.ts verifies shared policy drafts, clearing and bilingual editing. */
describe('Pikeway local risk exceptions', () => {
  it('retains the shared list across profile changes and explicitly saves clearing', () => {
    const form = reactive(createRiskControlDraft())
    const draft = usePikewayEngineDraft(form, ref([]), ref([]), {}, ref(null))
    draft.reset({
      ...form,
      cyber_policy_user_allowlist: '17, 18',
    } as unknown as ContentModerationConfig)
    expect(draft.userExceptions.value).toBe('17, 18')
    draft.userExceptions.value = '9007199254740993'
    draft.select('typesafe')
    draft.select('openai')
    const saved = draft.build()
    expect('payload' in saved).toBe(true)
    if ('payload' in saved) {
      expect(saved.payload.cyber_policy_user_allowlist).toBe('9007199254740993')
      expect(saved.payload.engine_configs?.typesafe?.cyber_policy_user_allowlist).toBeUndefined()
    }
    draft.userExceptions.value = ''
    const cleared = draft.build()
    if ('payload' in cleared) expect(cleared.payload.cyber_policy_user_allowlist).toBe('')
    draft.reset({ ...form } as unknown as ContentModerationConfig)
    expect(draft.userExceptions.value).toBe('')
  })

  it.each(['en', 'zh'])(
    'edits exact ID text and explains upstream boundaries in %s',
    async (locale) => {
      const wrapper = mount(PikewayRiskExceptions, {
        props: { modelValue: '' },
        global: { plugins: [createI18n({ legacy: false, locale, messages: {} })] },
      })
      await wrapper.get('textarea').setValue('9007199254740993, 17')
      expect(wrapper.emitted('update:modelValue')?.[0]).toEqual(['9007199254740993, 17'])
      expect(wrapper.text()).toContain(locale === 'zh' ? zh.title : en.title)
      expect(wrapper.text()).toContain(locale === 'zh' ? '上游内容拒绝' : 'Upstream authentication')
      await wrapper.setProps({ disabled: true })
      expect(wrapper.get('textarea').attributes('disabled')).toBeDefined()
      wrapper.unmount()
    },
  )
})
