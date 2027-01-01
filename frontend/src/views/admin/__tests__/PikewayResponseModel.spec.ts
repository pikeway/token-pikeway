import { useProtocolCatalogFixture } from '@/__tests__/helpers/protocolCatalog'
import { defineComponent } from 'vue'
import { createPinia } from 'pinia'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import GroupsView from '../GroupsView.vue'
import { defaultRoutingPolicy } from '@/components/admin/group/routingPolicy'
import type { AdminGroup } from '@/api/groups.types'

// PikewayResponseModel.spec.ts checks group editor disclosure opt-in persistence and
// asynchronous provider searches. Mounted components or pure helper calls exercise the real
// owning implementation, while controlled API and display dependencies expose the observable
// updates asserted by each scenario.

// Hoisted group and provider mocks control asynchronous search and persistence outcomes, while
// showError records the validation notifications asserted below.
const { groups, providers, showError } = vi.hoisted(() => ({
  groups: {
    list: vi.fn(),
    getAll: vi.fn(),
    getModelsListCandidates: vi.fn(),
    getUsageSummary: vi.fn(),
    getCapacitySummary: vi.fn(),
    create: vi.fn(),
    update: vi.fn(),
  },
  providers: { list: vi.fn(), getById: vi.fn() },
  showError: vi.fn(),
}))
vi.mock('@/api/admin', () => ({ adminAPI: { groups, providers } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess: vi.fn() }) }))
vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ isAdmin: true, user: { role: 'admin' } }),
}))
vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({ isCurrentStep: vi.fn(() => false), nextStep: vi.fn() }),
}))
vi.mock('vue-i18n', async () => ({
  ...(await vi.importActual('vue-i18n')),
  useI18n: () => ({ t: (key: string) => key }),
}))

// Dialog, Page, Layout, and Table expose editor slots and row actions while allowing the real
// group form and tab controls to mount.
const Dialog = defineComponent({
  props: ['show'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
})
const Page = defineComponent({
  template: '<div><slot name="filters" /><slot name="table" /></div>',
})
const Layout = defineComponent({ template: '<div><slot /></div>' })
const Table = defineComponent({
  props: ['data'],
  template:
    '<div><div v-for="row in data" :key="row.id"><slot name="cell-actions" :row="row" /></div></div>',
})
// wrappers retains mounted page instances so test teardown can unmount them and remove the DOM
// used by tab and focus assertions.
const wrappers: VueWrapper[] = []

// group creates the saved group fixture used by tabbed editor integration tests.
function group(): AdminGroup {
  // The fixture supplies fields used by the rendered form; edit hydration supplies defaults for
  // absent optional settings.
  return {
    id: 42,
    name: 'Existing',
    rate_multiplier: 1,
    status: 'active',
    scheduler_type: 'basic',
    is_exclusive: false,
    model_routing: null,
    supported_model_scopes: ['claude', 'gemini_text', 'gemini_image'],
  } as AdminGroup
}

// open mounts the group page and opens its create or edit dialog. Callers choose the mode and
// saved-field overrides; the helper waits for API work so subsequent interactions address the
// ready form.
async function open(
  mode: 'create' | 'edit',
  _providerType: string,
  overrides: Partial<AdminGroup> = {},
) {
  groups.list.mockResolvedValue({ items: [{ ...group(), ...overrides }], total: 1, pages: 1 })
  const wrapper = mount(GroupsView, {
    attachTo: document.body,
    global: {
      plugins: [createPinia()],
      stubs: {
        AppLayout: Layout,
        TablePageLayout: Page,
        BaseDialog: Dialog,
        DataTable: Table,
        Select: true,
        Icon: true,
        PlatformIcon: true,
        ProviderIcon: true,
        Pagination: true,
        ConfirmDialog: true,
        EmptyState: true,
        GroupCapacityBadge: true,
        GroupRateMultipliersModal: true,
        GroupRPMOverridesModal: true,
        GroupAdvancedSchedulerOverridesModal: true,
        VueDraggable: true,
      },
    },
  })
  wrappers.push(wrapper)
  await flushPromises()
  const button =
    mode === 'create'
      ? wrapper.get('[data-tour="groups-create-btn"]')
      : wrapper.findAll('button').find((button) => button.text() === 'common.edit')!
  await button.trigger('click')
  await flushPromises()
  if (mode === 'create') {
    await wrapper.get('[data-group-field="name"] input').setValue('New group')
  }
  return wrapper
}

// tab selects the named group settings tab and waits for pending view updates.
async function tab(wrapper: VueWrapper, name: string) {
  await wrapper.get(`[data-settings-tab-button="${name}"]`).trigger('click')
  await flushPromises()
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  providers.list.mockResolvedValue({ items: [] })
  groups.getAll.mockResolvedValue([])
  groups.getModelsListCandidates.mockResolvedValue(['gpt-test'])
  groups.getUsageSummary.mockResolvedValue([])
  groups.getCapacitySummary.mockResolvedValue([])
  groups.create.mockResolvedValue({ id: 43 })
  groups.update.mockResolvedValue({ id: 42 })
})
afterEach(() => {
  vi.useRealTimers()
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
  document.body.innerHTML = ''
})

useProtocolCatalogFixture()

// Response model disclosure defaults to private and survives both save paths and reopening.
it.each(['create', 'edit'] as const)('%s 保存实际响应模型展示开关', async (mode) => {
  const policy = {
    ...defaultRoutingPolicy(),
    features_config: { web_search_emulation: { anthropic: true } },
  }
  const wrapper = await open(mode, 'mixed', { routing_policy: policy })
  await tab(wrapper, 'models')
  const selector = '[data-setting="expose_response_model"]'
  expect(wrapper.get(selector).attributes('aria-checked')).toBe('false')
  await wrapper.get(selector).trigger('click')
  await wrapper.get(`#${mode}-group-form`).trigger('submit')
  await flushPromises()
  const payload =
    mode === 'create' ? groups.create.mock.calls[0][0] : groups.update.mock.calls[0][1]
  expect(payload.routing_policy.features_config.expose_response_model).toBe(true)
  expect(policy.features_config).toEqual({ web_search_emulation: { anthropic: true } })
  const reopened = await open('edit', 'mixed', { routing_policy: payload.routing_policy })
  await tab(reopened, 'models')
  expect(reopened.get(selector).attributes('aria-checked')).toBe('true')
  await reopened.get(selector).trigger('click')
  await reopened.get('#edit-group-form').trigger('submit')
  await flushPromises()
  expect(
    groups.update.mock.lastCall?.[1].routing_policy.features_config.expose_response_model,
  ).toBe(false)
  if (mode === 'edit') {
    expect(payload.routing_policy.features_config.web_search_emulation).toEqual({ anthropic: true })
  }
})
