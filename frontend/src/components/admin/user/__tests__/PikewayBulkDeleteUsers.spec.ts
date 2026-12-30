import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/locales/en'
import PikewayBulkDeleteUsers from '../PikewayBulkDeleteUsers.vue'
import { pikewayRunBulk } from '@/api/pikewayBulk'

// PikewayBulkDeleteUsers.spec.ts verifies confirmation, bounded concurrency, partial deletion results, and explicit retries through mocked single-user endpoints.

const { deleteUser } = vi.hoisted(() => ({ deleteUser: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { users: { delete: deleteUser } } }))

describe('Pikeway selected user deletion', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })
  it('snapshots confirmed targets and reports failures without retrying successful users', async () => {
    deleteUser.mockImplementation(async (id) => {
      if (id === 2) throw new Error('protected')
      return { message: 'deleted' }
    })
    const wrapper = mount(PikewayBulkDeleteUsers, {
      props: { selectedIds: [1, 2] },
      global: {
        plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
        stubs: {
          BaseDialog: {
            props: ['show'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })
    await wrapper.get('[data-test="pikeway-bulk-delete-users"]').trigger('click')
    expect(deleteUser).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="bulk-delete-submit"]').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ selectedIds: [3] })
    await wrapper.get('[data-test="bulk-delete-confirm"]').setValue(true)
    await wrapper.get('[data-test="bulk-delete-submit"]').trigger('click')
    await flushPromises()
    expect(deleteUser.mock.calls).toEqual([[1], [2]])
    expect(wrapper.emitted('completed')?.[0]).toEqual([[1]])
    expect(wrapper.text()).toContain('1 succeeded; 1 failed')
    expect(wrapper.text()).toContain('#2: protected')
    deleteUser.mockResolvedValue({ message: 'deleted' })
    await wrapper.get('[data-test="bulk-delete-confirm"]').setValue(true)
    await wrapper.get('[data-test="bulk-delete-submit"]').trigger('click')
    await flushPromises()
    expect(deleteUser.mock.calls).toEqual([[1], [2], [2]])
  })
  it('caps concurrent requests at four, deduplicates targets, and records each failure', async () => {
    const releases: Array<() => void> = []
    let active = 0
    let peak = 0
    const operation = vi.fn(async (id: number) => {
      active++
      peak = Math.max(peak, active)
      await new Promise<void>((resolve) => releases.push(resolve))
      active--
      if (id === 3) throw new Error('denied')
      return id
    })
    const pending = pikewayRunBulk([1, 2, 3, 4, 5, 6, 1], operation)
    expect(operation).toHaveBeenCalledTimes(4)
    releases.splice(0).forEach((release) => release())
    await flushPromises()
    expect(operation).toHaveBeenCalledTimes(6)
    releases.splice(0).forEach((release) => release())
    const results = await pending
    expect(peak).toBe(4)
    expect(results.map((item) => item.id)).toEqual([1, 2, 3, 4, 5, 6])
    expect(results.filter((item) => !item.success).map((item) => item.id)).toEqual([3])
  })
})
