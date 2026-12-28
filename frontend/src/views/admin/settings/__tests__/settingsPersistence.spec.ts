import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { SystemSettings, UpdateSettingsRequest } from '@/api/admin/settings.types'
import { useSettingsPersistence, type SettingsPersistenceActions } from '../settingsPersistence'

// settingsPersistence.spec.ts checks which security switches a bulk save sends. Another
// administrator can change them while this page is open, so untouched ones stay out.

const { getSettings, updateSettings } = vi.hoisted(() => ({
  getSettings: vi.fn(),
  updateSettings: vi.fn(),
}))
vi.mock('@/api/admin', () => ({ adminAPI: { settings: { getSettings, updateSettings } } }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: vi.fn(), fetchPublicSettings: vi.fn() }),
}))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({ fetch: vi.fn() }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

const switches = { totp_enabled: true, session_binding_enabled: false, step_up_enabled: false }

describe('useSettingsPersistence', () => {
  beforeEach(() => {
    getSettings.mockReset().mockResolvedValue({ ...switches })
    updateSettings.mockReset().mockImplementation(async (payload) => ({ ...switches, ...payload }))
  })

  it('sends only the security switches changed on this page', async () => {
    let form: UpdateSettingsRequest = { ...switches, site_name: 'Site', step_up_enabled: true }
    const { loadSettings, saveSettings } = useSettingsPersistence({
      favicon: { reset: vi.fn(), prepare: vi.fn() },
      buildPayload: () => ({ ...form }),
      applyLoadedSettings: vi.fn(),
      applyUpdatedSettings: (updated: SystemSettings) => {
        form = { ...form, step_up_enabled: updated.step_up_enabled }
      },
      loadWebSearchConfig: vi.fn(),
      saveWebSearchConfig: vi.fn().mockResolvedValue(true),
      loadCreativeModelCandidates: vi.fn(),
      markSettingsClean: vi.fn(),
      afterLoad: vi.fn(),
    } as unknown as SettingsPersistenceActions)
    await loadSettings()

    await expect(saveSettings()).resolves.toBe(true)
    expect(updateSettings).toHaveBeenLastCalledWith({ site_name: 'Site', step_up_enabled: true })
    await saveSettings()
    expect(updateSettings).toHaveBeenLastCalledWith({ site_name: 'Site' })
  })
})
