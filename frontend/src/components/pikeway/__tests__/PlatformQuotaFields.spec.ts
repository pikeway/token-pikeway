// PlatformQuotaFields.spec.ts verifies loading, changing and removing a user's platform limits.

import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PlatformQuotaFields from '../PlatformQuotaFields.vue'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'

const api = vi.hoisted(() => ({ getPlatformQuotas: vi.fn(), setPlatformQuotas: vi.fn() }))
vi.mock('@/api/pikewayPlatformQuota', () => api)
vi.mock('vue-i18n', async (original) => ({
  ...(await original<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

const row = (platform: string, daily: number | null = null) => ({
  platform,
  daily_limit_usd: daily,
  weekly_limit_usd: null,
  monthly_limit_usd: null,
  daily_usage_usd: 1,
  weekly_usage_usd: 2,
  monthly_usage_usd: 3,
})

async function open() {
  const wrapper = mount(PlatformQuotaFields, { props: { userId: 7 } })
  await flushPromises()
  const save = () => (wrapper.vm as unknown as { save: () => Promise<void> }).save()
  return { wrapper, save }
}

describe('PlatformQuotaFields', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.getPlatformQuotas.mockResolvedValue([row('openai', 5), row('anthropic')])
  })

  it('saves nothing without a change', async () => {
    const { save } = await open()
    await save()
    expect(api.setPlatformQuotas).not.toHaveBeenCalled()
  })

  it('keeps 0 as a limit and leaves out platforms without limits', async () => {
    const { wrapper, save } = await open()
    await wrapper.get('[data-testid="platform-quota-openai-daily"]').setValue('')
    await wrapper.get('[data-testid="platform-quota-anthropic-weekly"]').setValue('0')
    await save()
    expect(api.setPlatformQuotas).toHaveBeenCalledWith(7, {
      anthropic: { daily_limit_usd: null, weekly_limit_usd: 0, monthly_limit_usd: null },
    })
  })

  it('removes all limits when switched off', async () => {
    const { wrapper, save } = await open()
    wrapper.getComponent(SettingToggleRow).vm.$emit('update:modelValue', false)
    await save()
    expect(api.setPlatformQuotas).toHaveBeenCalledWith(7, {})
  })

  it('never overwrites limits it could not load', async () => {
    api.getPlatformQuotas.mockRejectedValue(new Error('down'))
    const { save } = await open()
    await save()
    expect(api.setPlatformQuotas).not.toHaveBeenCalled()
  })
})
