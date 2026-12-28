import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import UserAllowedGroupsModal from '../UserAllowedGroupsModal.vue'
import type { AdminUser } from '@/api/admin/users.types'

// UserAllowedGroupsModal.spec.ts checks that group access can be saved only after the current
// settings were loaded.

const { listGroups, updateUser } = vi.hoisted(() => ({
  listGroups: vi.fn(),
  updateUser: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: { groups: { list: listGroups }, users: { update: updateUser } },
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }),
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

// openModal mounts the dialog hidden and opens it, which starts the group request.
async function openModal() {
  const wrapper = mount(UserAllowedGroupsModal, {
    props: {
      show: false,
      user: { id: 7, email: 'user@example.com', allowed_groups: [1] } as unknown as AdminUser,
    },
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Icon: true,
        UserAvatar: true,
      },
    },
  })
  await wrapper.setProps({ show: true })
  return wrapper
}

describe('UserAllowedGroupsModal', () => {
  beforeEach(() => {
    listGroups.mockReset()
    updateUser.mockReset().mockResolvedValue({})
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  // Saving an unloaded draft would send empty lists and remove the customer's groups.
  it('keeps saving disabled when the groups could not be loaded', async () => {
    listGroups.mockRejectedValue(new Error('offline'))
    const wrapper = await openModal()
    const save = wrapper.get('button.btn-primary')
    expect(save.attributes('disabled')).toBeDefined()
    await flushPromises()
    expect(save.attributes('disabled')).toBeDefined()
    await save.trigger('click')
    expect(updateUser).not.toHaveBeenCalled()
  })

  it('saves the loaded access after the groups arrived', async () => {
    listGroups.mockResolvedValue({
      items: [{ id: 1, name: 'A', status: 'active', is_exclusive: true, rate_multiplier: 1 }],
    })
    const wrapper = await openModal()
    await flushPromises()
    await wrapper.get('button.btn-primary').trigger('click')
    expect(updateUser).toHaveBeenCalledWith(7, expect.objectContaining({ allowed_groups: [1] }))
  })
})
