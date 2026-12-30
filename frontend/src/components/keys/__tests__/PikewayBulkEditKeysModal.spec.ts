import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import type { ApiKey } from '@/api/keys.types'
import PikewayBulkEditKeysModal from '../PikewayBulkEditKeysModal.vue'
import { usePikewayKeyBulk } from '../pikewayKeyBulk'

// PikewayBulkEditKeysModal.spec.ts exercises actual checked payloads, scope lookups, partial retries, and retained selection with mocked APIs.

const { update, groups, billing } = vi.hoisted(() => ({
  update: vi.fn(),
  groups: vi.fn(),
  billing: vi.fn(),
}))
vi.mock('@/api/keys', () => ({ keysAPI: { update, getBillingOptions: billing } }))
vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAvailable: groups } }))
const key = (id: number, extra: Partial<ApiKey> = {}) =>
  ({ id, name: `key-${id}`, status: 'active', ...extra }) as ApiKey
const dialog = {
  props: ['show'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
}
const select = {
  props: ['modelValue', 'options'],
  emits: ['update:modelValue'],
  template:
    '<div><button v-for="option in options" type="button" :data-value="option.value" @click="$emit(\'update:modelValue\', option.value)">{{ option.label }}</button></div>',
}
function mountModal(keys = [key(1), key(2)]) {
  return mount(PikewayBulkEditKeysModal, {
    props: { show: false, keys, scope: 'team' },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en, zh } })],
      stubs: {
        BaseDialog: dialog,
        Select: select,
        Toggle: true,
        RuleListEditor: true,
        ModelMappingEditor: true,
        DateTimePicker: true,
      },
    },
  })
}
async function open(wrapper: ReturnType<typeof mountModal>) {
  await wrapper.setProps({ show: true })
  await flushPromises()
}
async function apply(wrapper: ReturnType<typeof mountModal>) {
  await wrapper.get('[data-test="bulk-confirm"]').setValue(true)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

describe('Pikeway bulk key editing', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    groups.mockResolvedValue([{ id: 7, name: 'Group' }])
    billing.mockResolvedValue([
      { id: 9, plan_name: 'Plan', groups_restricted: true, applicable_groups: [7] },
    ])
    update.mockImplementation(async (id, patch) => ({ id, ...patch }))
  })
  it('submits only checked zero-valued limits, retains failures, and retries only failed keys', async () => {
    update.mockRejectedValueOnce(new Error('denied'))
    const wrapper = mountModal()
    await open(wrapper)
    expect(groups).toHaveBeenCalledWith('team', undefined, false)
    expect(billing).toHaveBeenCalledWith('team')
    await wrapper.get('#pikeway-bulk-quota-enabled').setValue(true)
    await apply(wrapper)
    expect(update.mock.calls).toEqual([
      [1, { quota: 0 }],
      [2, { quota: 0 }],
    ])
    expect(wrapper.emitted('completed')?.[0]).toEqual([[2]])
    expect(wrapper.text()).toContain('1 succeeded; 1 failed')
    expect(wrapper.text()).toContain('denied')
    expect(wrapper.get('[data-test="bulk-confirm"]').element).toHaveProperty('checked', false)
    await apply(wrapper)
    expect(update.mock.calls[2]).toEqual([1, { quota: 0 }])
    expect(wrapper.emitted('completed')?.[1]).toEqual([[1]])
  })
  it('requires explicit confirmation and at least one valid selected field', async () => {
    const wrapper = mountModal()
    await open(wrapper)
    await wrapper.get('form').trigger('submit')
    expect(update).not.toHaveBeenCalled()
    await apply(wrapper)
    expect(wrapper.text()).toContain('Check at least one field')
    await wrapper.get('#pikeway-bulk-rpm_limit-enabled').setValue(true)
    await wrapper.get('input[aria-label="Requests per minute (RPM)"]').setValue('1.5')
    await apply(wrapper)
    expect(update).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('finite nonnegative')
  })
  it('replaces routing explicitly and binds the selected subscription without extra fields', async () => {
    const wrapper = mountModal([key(1, { is_composite: true })])
    await open(wrapper)
    await wrapper.get('#pikeway-bulk-routing-enabled').setValue(true)
    await wrapper.get('[data-value="7"]').trigger('click')
    await wrapper.get('#pikeway-bulk-billing-enabled').setValue(true)
    await wrapper.get('[data-value="subscription"]').trigger('click')
    await wrapper.get('[data-value="9"]').trigger('click')
    await flushPromises()
    expect(groups).toHaveBeenLastCalledWith('team', 9, false)
    await apply(wrapper)
    expect(update).toHaveBeenCalledWith(1, {
      is_composite: false,
      group_id: 7,
      billing_mode: 'subscription',
      preferred_subscription_id: 9,
    })
  })
  it('preserves composite routing and subscription when editing unrelated fields and rejects owner-locked status writes', async () => {
    const wrapper = mountModal([
      key(1, {
        is_composite: true,
        billing_mode: 'subscription',
        preferred_subscription_id: 9,
        team_owner_disabled: true,
      }),
    ])
    await open(wrapper)
    await wrapper.get('#pikeway-bulk-quota-enabled').setValue(true)
    await apply(wrapper)
    expect(update).toHaveBeenCalledWith(1, { quota: 0 })
    await wrapper.setProps({ show: false })
    await open(wrapper)
    await wrapper.get('#pikeway-bulk-status-enabled').setValue(true)
    await apply(wrapper)
    expect(update).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('completed')?.[1]).toEqual([[]])
  })
  it('validates composite prefixes and saves only explicitly selected composite routing', async () => {
    const wrapper = mountModal([key(1)])
    await open(wrapper)
    await wrapper.get('#pikeway-bulk-routing-enabled').setValue(true)
    wrapper.findComponent({ name: 'Toggle' }).vm.$emit('update:modelValue', true)
    await flushPromises()
    const editor = wrapper.findComponent({ name: 'RuleListEditor' })
    const bindings = editor.props('items') as Array<{ group_id: number; prefix: string }>
    bindings.push({ group_id: 7, prefix: 'bad/prefix' })
    await apply(wrapper)
    expect(update).not.toHaveBeenCalled()
    bindings[0]!.prefix = ' project '
    await apply(wrapper)
    expect(update).toHaveBeenCalledWith(1, {
      is_composite: true,
      composite_groups: [{ group_id: 7, prefix: 'project' }],
    })
  })
  it('clears only selected IP and expiry fields and uses shared model redirect conversion', async () => {
    const wrapper = mountModal([key(1)])
    await open(wrapper)
    await wrapper.get('#pikeway-bulk-ip_whitelist-enabled').setValue(true)
    await wrapper.get('#pikeway-bulk-expiry-enabled').setValue(true)
    await wrapper.get('#pikeway-bulk-models-enabled').setValue(true)
    wrapper
      .findComponent({ name: 'ModelMappingEditor' })
      .vm.$emit('update:modelValue', [{ from: ' alias ', to: ' target ' }])
    await apply(wrapper)
    expect(update).toHaveBeenCalledWith(1, {
      ip_whitelist: [],
      expires_at: '',
      model_mapping: { alias: 'target' },
    })
  })
  it('retains snapshots across pages, removes successes only, and clears on scope changes', async () => {
    const rows = ref([key(1)])
    const scope = ref<'personal' | 'team'>('personal')
    const reload = vi.fn().mockResolvedValue(undefined)
    const bulk = usePikewayKeyBulk(rows, scope, reload)
    bulk.setIds([1])
    expect(bulk.keys.map((item) => item.id)).toEqual([1])
    rows.value = [key(2)]
    bulk.setIds([1, 2])
    expect(bulk.keys.map((item) => item.id)).toEqual([1, 2])
    await bulk.completed([1])
    expect(bulk.ids).toEqual([2])
    expect(reload).toHaveBeenCalledOnce()
    scope.value = 'team'
    expect(bulk.ids).toEqual([])
    expect(bulk.keys).toEqual([])
  })
})
