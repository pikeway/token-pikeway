import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import GroupRateMultipliersModal from '../GroupRateMultipliersModal.vue'
import GroupRPMOverridesModal from '../GroupRPMOverridesModal.vue'
import type { AdminGroup } from '@/api/groups.types'

// groupOverrideModals.spec.ts checks both per-user override dialogs of a group: rows must belong
// to the selected group, and only values that the server accepts may enter the draft.

const api = vi.hoisted(() => ({
  getGroupRateMultipliers: vi.fn(),
  batchSetGroupRateMultipliers: vi.fn(),
  getGroupRPMOverrides: vi.fn(),
  batchSetGroupRPMOverrides: vi.fn(),
}))

vi.mock('@/api/admin', () => ({ adminAPI: { groups: api, users: { list: vi.fn() } } }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }),
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

// row builds one stored override that both dialogs can display.
const row = (userId: number) => ({
  user_id: userId,
  user_name: `user${userId}`,
  user_email: `user${userId}@example.com`,
  user_notes: '',
  user_status: 'active',
  rate_multiplier: 1.5,
  rpm_override: 10,
})
// group builds the selected group; only its identity matters here.
const group = (id: number) => ({ id, name: `g${id}`, rate_multiplier: 1 }) as AdminGroup

const dialogs = [
  {
    name: 'rate',
    component: GroupRateMultipliersModal,
    load: api.getGroupRateMultipliers,
    save: api.batchSetGroupRateMultipliers,
    field: 'rate_multiplier',
    rejected: ['0', '-2'],
    accepted: ['2.5', 2.5] as const,
  },
  {
    name: 'rpm',
    component: GroupRPMOverridesModal,
    load: api.getGroupRPMOverrides,
    save: api.batchSetGroupRPMOverrides,
    field: 'rpm_override',
    rejected: ['12.5', '-1'],
    accepted: ['1e3', 1000] as const,
  },
]

describe.each(dialogs)('$name override dialog', (dialog) => {
  // open mounts the dialog hidden and opens it for the first group.
  const open = async () => {
    const wrapper = mount(dialog.component, {
      props: { show: false, group: group(1) },
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /></div>' },
          Icon: true,
          Pagination: true,
        },
      },
    })
    await wrapper.setProps({ show: true })
    return wrapper
  }

  beforeEach(() => {
    dialog.load.mockReset().mockResolvedValue([])
    dialog.save.mockReset().mockResolvedValue(undefined)
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  it('drops the late response of a previously opened group', async () => {
    let finishFirst!: (rows: unknown) => void
    dialog.load
      .mockReturnValueOnce(new Promise((resolve) => (finishFirst = resolve)))
      .mockResolvedValueOnce([row(2)])
    const wrapper = await open()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, group: group(2) })
    await flushPromises()
    finishFirst([row(1)])
    await flushPromises()

    expect(wrapper.text()).toContain('user2@example.com')
    expect(wrapper.text()).not.toContain('user1@example.com')
  })

  it('keeps only values that the server accepts', async () => {
    dialog.load.mockResolvedValue([row(1)])
    const wrapper = await open()
    await flushPromises()
    const input = wrapper.get('tbody input')
    for (const value of dialog.rejected) {
      await input.setValue(value)
      expect(wrapper.text()).not.toContain('admin.groups.unsavedChanges')
    }
    await input.setValue(dialog.accepted[0])
    await wrapper
      .findAll('button')
      .find((button) => button.text().includes('common.save'))!
      .trigger('click')
    expect(dialog.save).toHaveBeenCalledWith(1, [
      { user_id: 1, [dialog.field]: dialog.accepted[1] },
    ])
  })

  it('removes its document listener on unmount', async () => {
    const add = vi.spyOn(document, 'addEventListener')
    const remove = vi.spyOn(document, 'removeEventListener')
    const wrapper = await open()
    const handler = add.mock.calls.find(([type]) => type === 'click')?.[1]
    wrapper.unmount()
    expect(remove).toHaveBeenCalledWith('click', handler)
  })
})
