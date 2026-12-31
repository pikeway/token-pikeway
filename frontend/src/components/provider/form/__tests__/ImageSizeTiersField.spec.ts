import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ImageSizeTiersField from '../ImageSizeTiersField.vue'

// ImageSizeTiersField.spec.ts checks the order of the emitted size tiers and
// that an empty selection removes the limit.

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('ImageSizeTiersField', () => {
  // Choices are emitted in size order, and clearing the last one lifts the limit.
  it('emits the accepted tiers in size order', async () => {
    const wrapper = mount(ImageSizeTiersField, { props: { modelValue: ['4K'] } })
    await wrapper.get('[data-testid="image-size-tier-1K"]').setValue(true)
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([['1K', '4K']])
    await wrapper.setProps({ modelValue: ['4K'] })
    await wrapper.get('[data-testid="image-size-tier-4K"]').setValue(false)
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([[]])
  })
})
