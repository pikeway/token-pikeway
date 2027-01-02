import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'
import {
  createSettingsSaveRegistry,
  settingsSaveRegistryKey,
} from '@/composables/useSettingsSaveRegistry'
import PikewayLoopGuardSettings from '../PikewayLoopGuardSettings.vue'

/** PikewayLoopGuardSettings.spec.ts saves the switch through the page registry. */
const { getPikewayLoopGuard, updatePikewayLoopGuard } = vi.hoisted(() => ({
  getPikewayLoopGuard: vi.fn(),
  updatePikewayLoopGuard: vi.fn(),
}))
vi.mock('@/api/admin/pikewayLoopGuard', () => ({ getPikewayLoopGuard, updatePikewayLoopGuard }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

async function setup() {
  const registry = createSettingsSaveRegistry()
  const wrapper = mount(PikewayLoopGuardSettings, {
    global: {
      provide: { [settingsSaveRegistryKey as symbol]: registry.registry },
      stubs: {
        SettingsCard: { template: '<div><slot/></div>' },
        SettingsSection: { template: '<section><slot/></section>' },
        SettingsNotice: { template: '<div><slot/></div>' },
        SettingToggleRow: true,
      },
    },
  })
  await flushPromises()
  return { registry, wrapper, toggle: wrapper.getComponent(SettingToggleRow) }
}

beforeEach(() => {
  vi.clearAllMocks()
  getPikewayLoopGuard.mockResolvedValue({ enabled: true })
  updatePikewayLoopGuard.mockImplementation((enabled: boolean) => Promise.resolve({ enabled }))
})

describe('loop check switch', () => {
  it('shows the stored state and saves a change', async () => {
    const { registry, toggle } = await setup()
    expect(toggle.props('modelValue')).toBe(true)
    expect(registry.dirty.value).toBe(false)
    toggle.vm.$emit('update:modelValue', false)
    await flushPromises()
    expect(registry.dirty.value).toBe(true)
    expect(await registry.saveDirty()).toBe(true)
    expect(updatePikewayLoopGuard).toHaveBeenCalledWith(false)
    expect(registry.dirty.value).toBe(false)
  })

  it('locks the switch when the state is unknown', async () => {
    getPikewayLoopGuard.mockRejectedValue(new Error('offline'))
    const { registry, toggle } = await setup()
    expect(toggle.props('disabled')).toBe(true)
    await registry.saveDirty()
    expect(updatePikewayLoopGuard).not.toHaveBeenCalled()
  })

  it('keeps the change when saving fails', async () => {
    updatePikewayLoopGuard.mockRejectedValue(new Error('offline'))
    const { registry, toggle } = await setup()
    toggle.vm.$emit('update:modelValue', false)
    await flushPromises()
    expect(await registry.saveDirty()).toBe(false)
    expect(registry.dirty.value).toBe(true)
  })
})
