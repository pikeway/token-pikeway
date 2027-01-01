import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import GroupSharedResourcesField from '../GroupSharedResourcesField.vue'
import { defaultRoutingPolicy } from '../routingPolicy'

// GroupSharedResourcesField.spec.ts verifies list parsing, removal of the setting when the
// field is empty, and preservation of unrelated feature settings.

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

// mountField renders the field with features as the saved feature settings and feeds
// every emitted draft back, as the group form does.
function mountField(features: Record<string, unknown>) {
  const wrapper = mount(GroupSharedResourcesField, {
    props: {
      idPrefix: 'test',
      modelValue: { ...defaultRoutingPolicy(), features_config: features },
      'onUpdate:modelValue': (value: unknown) => wrapper.setProps({ modelValue: value as never }),
    },
  })
  return wrapper
}

describe('GroupSharedResourcesField', () => {
  it('stores one ID per line and keeps other settings', async () => {
    const wrapper = mountField({ codex_model_catalog: false })
    const field = wrapper.get('textarea')
    await field.setValue(' vs_1 \n\nfiles/a\nvs_1\n')
    expect(wrapper.props('modelValue').features_config).toEqual({
      codex_model_catalog: false,
      shared_upstream_resources: ['vs_1', 'files/a'],
    })
    expect(field.element.value).toBe(' vs_1 \n\nfiles/a\nvs_1\n')
  })

  it('removes the setting when the field is emptied', async () => {
    const wrapper = mountField({ shared_upstream_resources: ['vs_1'] })
    const field = wrapper.get('textarea')
    expect(field.element.value).toBe('vs_1')
    await field.setValue('')
    expect(wrapper.props('modelValue').features_config).toEqual({})
  })

  it('follows a replaced draft', async () => {
    const wrapper = mountField({ shared_upstream_resources: ['vs_1'] })
    await wrapper.setProps({
      modelValue: {
        ...defaultRoutingPolicy(),
        features_config: { shared_upstream_resources: ['vs_2', 3] },
      },
    })
    expect(wrapper.get('textarea').element.value).toBe('vs_2')
  })
})
