import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { Provider } from '@/api/admin/providers.types'
import ProviderPriorityCell from '../ProviderPriorityCell.vue'

// ProviderPriorityCell.spec.ts checks that quick steps become one priority-only update,
// that typed values are clamped, and that a failed save restores the stored value.

const { update, showError } = vi.hoisted(() => ({ update: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { providers: { update } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

// mountCell renders the control for a provider with the given stored priority.
const mountCell = (priority: number) =>
  mount(ProviderPriorityCell, {
    props: { provider: { id: 7, priority } as Provider },
    global: { stubs: { Icon: true } },
    attachTo: document.body,
  })

describe('ProviderPriorityCell', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    showError.mockReset()
    update.mockReset().mockImplementation(async (id, changes) => ({ id, ...changes }))
  })
  afterEach(() => vi.useRealTimers())

  it('merges quick steps into one update', async () => {
    const wrapper = mountCell(3)
    const increment = wrapper.get('[data-testid="provider-priority-increment"]')
    await increment.trigger('click')
    await increment.trigger('click')
    expect(update).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(500)
    expect(update).toHaveBeenCalledExactlyOnceWith(7, { priority: 5 })
    expect(wrapper.emitted('updated')).toEqual([[{ id: 7, priority: 5 }]])
    wrapper.unmount()
  })

  it('saves a pending step when the row disappears', async () => {
    const wrapper = mountCell(3)
    await wrapper.get('[data-testid="provider-priority-decrement"]').trigger('click')
    wrapper.unmount()
    expect(update).toHaveBeenCalledExactlyOnceWith(7, { priority: 2 })
  })

  it('clamps typed values and cancels with Escape', async () => {
    const wrapper = mountCell(3)
    const type = async (value: string, key: string) => {
      await wrapper.get('[data-testid="provider-priority-value"]').trigger('click')
      const input = wrapper.get('[data-testid="provider-priority-input"]')
      await input.setValue(value)
      await input.trigger('keydown', { key })
      await flushPromises()
    }
    await type('9', 'Escape')
    expect(update).not.toHaveBeenCalled()
    await type('0', 'Enter')
    expect(update).toHaveBeenCalledExactlyOnceWith(7, { priority: 1 })
    wrapper.unmount()
  })

  it('restores the stored value after a failed save', async () => {
    update.mockRejectedValue({ message: 'denied' })
    const wrapper = mountCell(3)
    await wrapper.get('[data-testid="provider-priority-increment"]').trigger('click')
    await vi.advanceTimersByTimeAsync(500)
    expect(showError).toHaveBeenCalledWith('denied')
    expect(wrapper.get('[data-testid="provider-priority-value"]').text()).toBe('3')
    wrapper.unmount()
  })
})
