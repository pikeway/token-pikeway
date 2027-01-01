import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { ref } from 'vue'
import type { PluginTrafficLimits } from '@/api/admin/plugins.types'
import type { AdminGroup } from '@/api/groups.types'
import PluginTrafficFields from '../PluginTrafficFields.vue'

// PluginTrafficFields.spec.ts checks the policy draft of plugins that inspect model
// traffic: safe defaults, bounds of the time limit, and groups that were deleted.

const wrappers: VueWrapper[] = []
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key, locale: ref('en') }),
}))
afterEach(() => {
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
})

/** mountFields shows two groups with the given accepted policy. */
function mountFields(value?: PluginTrafficLimits) {
  const groups = [
    { id: 4, name: 'Internal', rate_multiplier: 1, status: 'active' },
    { id: 9, name: 'Public', rate_multiplier: 1, status: 'active' },
  ] as AdminGroup[]
  const wrapper = mount(PluginTrafficFields, {
    props: { value, groups },
    global: { stubs: { GroupBadge: true } },
  })
  wrappers.push(wrapper)
  return wrapper
}

describe('plugin traffic policy', () => {
  // An absent policy inspects nothing and refuses requests on failure once enabled.
  it('starts from the defaults of the backend', async () => {
    const wrapper = mountFields()
    expect(wrapper.vm.dirty).toBe(false)
    expect(wrapper.vm.validate()).toEqual({ group_ids: [], on_failure: 'reject', timeout_ms: 2000 })
    await wrapper.get('input[value="skip"]').setValue(true)
    expect(wrapper.vm.dirty).toBe(true)
    wrapper.vm.reset()
    await flushPromises()
    expect(wrapper.vm.dirty).toBe(false)
  })

  // The time limit follows the backend bounds, and an invalid draft stays visible.
  it.each(['', '49', '10001', '1.5', '2e3'])('rejects the time limit %s', async (text) => {
    const wrapper = mountFields()
    await wrapper.get('#plugin-traffic-timeout').setValue(text)
    expect(wrapper.vm.validate()).toBeNull()
    await flushPromises()
    expect(wrapper.get('[data-invalid="true"]').text()).toContain('invalidTimeout')
    expect(wrapper.get<HTMLInputElement>('#plugin-traffic-timeout').element.value).toBe(text)
  })

  // A deleted group leaves the selection when the administrator saves.
  it('drops deleted groups and keeps the other values', () => {
    const wrapper = mountFields({ group_ids: [4, 77], on_failure: 'skip', timeout_ms: 50 })
    expect(wrapper.vm.validate()).toEqual({ group_ids: [4], on_failure: 'skip', timeout_ms: 50 })
  })
})
