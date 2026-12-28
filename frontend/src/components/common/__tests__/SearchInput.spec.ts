import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import SearchInput from '../SearchInput.vue'

// SearchInput.spec.ts checks when typed text is published, including text that is still being
// composed by an input method.

describe('SearchInput', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  // Pinyin letters arrive as input events before the user commits the Chinese word. Only the
  // committed word may reach the parent and start a search.
  it('waits for committed input-method text', async () => {
    const wrapper = mount(SearchInput, {
      props: { modelValue: '', debounceMs: 100 },
      global: { stubs: { Icon: true } },
    })
    const input = wrapper.get('input')

    await input.trigger('compositionstart')
    input.element.value = 'ce shi'
    await input.trigger('input')
    await vi.advanceTimersByTimeAsync(200)
    expect(wrapper.emitted()).not.toHaveProperty('update:modelValue')
    expect(wrapper.emitted()).not.toHaveProperty('search')

    input.element.value = '测试'
    await input.trigger('compositionend')
    await vi.advanceTimersByTimeAsync(200)
    expect(wrapper.emitted('update:modelValue')).toEqual([['测试']])
    expect(wrapper.emitted('search')).toEqual([['测试']])
  })
})
