import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

// AntigravityGateSelect.spec.ts covers loading and saving a group's gate mode.

const { getModes, setMode, showSuccess, showError } = vi.hoisted(() => ({
  getModes: vi.fn(),
  setMode: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))
vi.mock('@/api/pikewayAntigravityGate', () => ({
  getAntigravityGateModes: getModes,
  setAntigravityGateMode: setMode,
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess, showError }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (k: string) => k }),
}))

const SelectStub = {
  name: 'Select',
  props: ['modelValue', 'options', 'disabled'],
  emits: ['update:modelValue'],
  template: '<div />',
}

async function open(groupId: number) {
  const { default: Cell } = await import('../AntigravityGateSelect.vue')
  const wrapper = mount(Cell, { props: { groupId }, global: { stubs: { Select: SelectStub } } })
  await flushPromises()
  return wrapper
}

describe('AntigravityGateSelect', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.clearAllMocks()
    getModes.mockResolvedValue({ '7': 'log' })
  })

  it('shows the stored mode and saves a new one', async () => {
    setMode.mockResolvedValue(undefined)
    const s = (await open(7)).findComponent(SelectStub)
    expect(s.props('modelValue')).toBe('log')
    s.vm.$emit('update:modelValue', 'block')
    await flushPromises()
    expect(setMode).toHaveBeenCalledWith(7, 'block')
    expect(s.props('modelValue')).toBe('block')
  })

  it('keeps the old mode when saving fails', async () => {
    setMode.mockRejectedValue(new Error('x'))
    const s = (await open(7)).findComponent(SelectStub)
    s.vm.$emit('update:modelValue', 'block')
    await flushPromises()
    expect(showError).toHaveBeenCalled()
    expect(s.props('modelValue')).toBe('log')
  })

  it('stays disabled when the modes cannot be loaded, instead of claiming "off"', async () => {
    getModes.mockRejectedValue(new Error('x'))
    const s = (await open(7)).findComponent(SelectStub)
    expect(s.props('disabled')).toBe(true)
    expect(s.props('modelValue')).toBeNull()
  })
})
