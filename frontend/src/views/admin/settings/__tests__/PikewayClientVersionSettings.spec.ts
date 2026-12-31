import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PikewayClientVersionSettings from '../PikewayClientVersionSettings.vue'
import {
  createSettingsSaveRegistry,
  settingsSaveRegistryKey,
} from '@/composables/useSettingsSaveRegistry'

/** PikewayClientVersionSettings.spec.ts checks the real page save registry and failed writes. */
const { getPikewayClientVersion, updatePikewayClientVersion } = vi.hoisted(() => ({
  getPikewayClientVersion: vi.fn(),
  updatePikewayClientVersion: vi.fn(),
}))
vi.mock('@/api/admin/pikewayClientVersion', () => ({
  getPikewayClientVersion,
  updatePikewayClientVersion,
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const initial = {
  claude_code_client_version: '',
  claude_code_client_version_synced: '2.1.400',
  claude_code_version_auto_sync_enabled: true,
  effective_version: '2.1.400',
}

async function setup() {
  const registry = createSettingsSaveRegistry()
  const wrapper = mount(PikewayClientVersionSettings, {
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
  return { wrapper, registry }
}

beforeEach(() => {
  vi.clearAllMocks()
  getPikewayClientVersion.mockResolvedValue(initial)
  updatePikewayClientVersion.mockResolvedValue({
    ...initial,
    claude_code_client_version: '2.1.390',
    effective_version: '2.1.390',
  })
})

describe('client release settings', () => {
  it('hydrates effective and synchronized versions and saves a manual override', async () => {
    const { wrapper, registry } = await setup()
    expect(wrapper.text()).toContain('2.1.400')
    expect(registry.dirty.value).toBe(false)
    await wrapper.get('#pikeway-client-version-manual').setValue('2.1.390')
    expect(registry.dirty.value).toBe(true)
    expect(await registry.saveDirty()).toBe(true)
    expect(updatePikewayClientVersion).toHaveBeenCalledWith({
      claude_code_client_version: '2.1.390',
      claude_code_version_auto_sync_enabled: true,
    })
    expect(registry.dirty.value).toBe(false)
  })
  it('does not mark default values dirty or submit when the initial read fails', async () => {
    getPikewayClientVersion.mockRejectedValue(new Error('offline'))
    const { wrapper, registry } = await setup()
    expect(registry.dirty.value).toBe(false)
    expect(wrapper.get('#pikeway-client-version-manual').attributes('disabled')).toBeDefined()
    await registry.saveDirty()
    expect(updatePikewayClientVersion).not.toHaveBeenCalled()
  })
  it('retains the draft when saving fails', async () => {
    const { wrapper, registry } = await setup()
    updatePikewayClientVersion.mockRejectedValue(new Error('offline'))
    await wrapper.get('#pikeway-client-version-manual').setValue('2.1.390')
    expect(await registry.saveDirty()).toBe(false)
    expect(registry.dirty.value).toBe(true)
    expect(wrapper.get<HTMLInputElement>('#pikeway-client-version-manual').element.value).toBe(
      '2.1.390',
    )
  })
})
