import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import UserAttributeForm from '../UserAttributeForm.vue'

// UserAttributeForm.spec.ts checks the attribute values that the form publishes to its parent
// for number fields and after the selected user changes.

const { listEnabledDefinitions, getUserAttributeValues } = vi.hoisted(() => ({
  listEnabledDefinitions: vi.fn(),
  getUserAttributeValues: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: { userAttributes: { listEnabledDefinitions, getUserAttributeValues } },
}))

// The loading skeleton needs the installed translations, which these cases do not cover.
const global = { stubs: { ContentSkeleton: true } }

describe('UserAttributeForm', () => {
  beforeEach(() => {
    listEnabledDefinitions.mockReset().mockResolvedValue([{ id: 3, name: 'Seats', type: 'number' }])
    getUserAttributeValues.mockReset().mockResolvedValue([])
  })

  // The API binds string values, so a JSON number would make saving the user fail.
  it('publishes number fields as strings', async () => {
    const wrapper = mount(UserAttributeForm, { props: { modelValue: {} }, global })
    await flushPromises()
    await wrapper.get('input[type="number"]').setValue('42')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([{ 3: '42' }])
  })

  // The values of user 1 arrive after the administrator already opened user 2.
  it('drops the late response of a previously selected user', async () => {
    let finishFirst!: (values: unknown) => void
    getUserAttributeValues
      .mockReturnValueOnce(new Promise((resolve) => (finishFirst = resolve)))
      .mockResolvedValueOnce([{ attribute_id: 3, value: '2' }])
    const wrapper = mount(UserAttributeForm, { props: { modelValue: {}, userId: 1 }, global })
    await wrapper.setProps({ userId: 2 })
    await flushPromises()
    finishFirst([{ attribute_id: 3, value: '1' }])
    await flushPromises()

    expect(wrapper.emitted('update:modelValue')).toEqual([[{ 3: '2' }]])
  })
})
