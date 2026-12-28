import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import PikewayPoolStatusView from '../PikewayPoolStatusView.vue'

// PikewayPoolStatusView.spec.ts covers the customer switch and quota window names.

const { getPoolStatus, switchPoolAccount, showSuccess, showError } = vi.hoisted(() => ({
  getPoolStatus: vi.fn(),
  switchPoolAccount: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))
vi.mock('@/api/pikewayPoolStatus', () => ({ getPoolStatus, switchPoolAccount }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess, showError }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (k: string) => k, locale: { value: 'en' } }),
}))

const acc = (number: number, over = {}) => ({
  number,
  key: `k${number}`,
  platform: 'antigravity',
  kind: 'subscription',
  state: 'available',
  windows: [],
  in_use: 0,
  capacity: 10,
  waiting: 0,
  ...over,
})
const group = (accounts: object[], can_switch = true) => ({
  id: 1,
  name: 'g',
  can_switch,
  accounts,
  summary: { total: 0, available: 0, busy: 0, cooling: 0, unavailable: 0 },
})
const ConfirmStub = {
  name: 'ConfirmDialog',
  props: ['show'],
  emits: ['confirm', 'cancel'],
  template: '<div />',
}

describe('PikewayPoolStatusView', () => {
  let w: VueWrapper
  async function open(g: object) {
    getPoolStatus.mockResolvedValue([g])
    w = mount(PikewayPoolStatusView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Icon: true,
          ProviderIcon: true,
          ConfirmDialog: ConfirmStub,
        },
      },
    })
    await flushPromises()
    return w.findAll('[role="switch"]')
  }
  beforeEach(() => {
    vi.clearAllMocks()
    switchPoolAccount.mockResolvedValue(undefined)
  })
  afterEach(() => w.unmount())

  it('has no switch unless the group allows it', async () => {
    expect(await open(group([acc(1)], false))).toHaveLength(0)
  })

  it('switches an account off and reloads', async () => {
    const s = await open(group([acc(1), acc(2)]))
    await s[1].trigger('click')
    await flushPromises()
    expect(switchPoolAccount).toHaveBeenCalledWith(1, 'k2', false)
    expect(getPoolStatus).toHaveBeenCalledTimes(2)
  })

  it('asks before switching off the last account in service', async () => {
    const s = await open(group([acc(1), acc(2, { state: 'cooling' })]))
    await s[0].trigger('click')
    const dialog = w.findComponent(ConfirmStub)
    expect(dialog.props('show')).toBe(true)
    expect(switchPoolAccount).not.toHaveBeenCalled()
    dialog.vm.$emit('confirm')
    await flushPromises()
    expect(switchPoolAccount).toHaveBeenCalledWith(1, 'k1', false)
  })

  it('locks a shared account unless it is already off', async () => {
    const s = await open(
      group([
        acc(1, { shared: true }),
        acc(2, { shared: true, user_off: true, state: 'user_off' }),
      ]),
    )
    expect(s[0].attributes('disabled')).toBeDefined()
    expect(s[1].attributes('disabled')).toBeUndefined()
    await s[1].trigger('click')
    await flushPromises()
    expect(switchPoolAccount).toHaveBeenCalledWith(1, 'k2', true)
  })

  it('names each Antigravity model family', async () => {
    await open(
      group([
        acc(1, {
          windows: [
            { name: '5h', scope: 'gemini', scope_name: 'Gemini Models', used_percent: 12 },
            { name: '7d', scope: '3p', scope_name: 'Claude and GPT models', used_percent: 3 },
          ],
        }),
      ]),
    )
    expect(w.text()).toContain('5h Gemini · 12%')
    expect(w.text()).toContain('7d Claude/GPT · 3%')
  })
})
