import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import Select from '../Select.vue'

// pikewaySelect.spec.ts verifies manual model entry with empty or short catalogs
// and searches values stored under a caller-selected key.

vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

afterEach(() => {
  document.body.innerHTML = ''
})

describe('Pikeway model selection', () => {
  it.each([0, 1, 5])('allows manual entry with %s catalog options', async (count) => {
    const wrapper = mount(Select, {
      props: {
        modelValue: '',
        creatable: true,
        options: Array.from({ length: count }, (_, index) => ({
          label: `Catalog ${index}`,
          value: `catalog-${index}`,
        })),
      },
    })
    try {
      await wrapper.get('button').trigger('click')
      const input = document.querySelector<HTMLInputElement>('.select-search-input')!
      expect(input).not.toBeNull()
      input.value = 'custom-model'
      input.dispatchEvent(new Event('input', { bubbles: true }))
      await nextTick()
      document.querySelector<HTMLElement>('[role="option"]')!.click()
      expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['custom-model'])
    } finally {
      wrapper.unmount()
    }
  })

  it('finds a string value under a custom key without a matching label', async () => {
    const wrapper = mount(Select, {
      props: {
        modelValue: null,
        searchable: true,
        valueKey: 'id',
        options: [
          { id: 'vendor/private-model', label: 'Friendly model' },
          { id: 'other', label: 'Other model' },
        ],
      },
    })
    try {
      await wrapper.get('button').trigger('click')
      const input = document.querySelector<HTMLInputElement>('.select-search-input')!
      input.value = 'PRIVATE-model'
      input.dispatchEvent(new Event('input', { bubbles: true }))
      await nextTick()
      const options = document.querySelectorAll<HTMLElement>('[role="option"]')
      expect(options).toHaveLength(1)
      options[0]!.click()
      expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['vendor/private-model'])
    } finally {
      wrapper.unmount()
    }
  })
})
