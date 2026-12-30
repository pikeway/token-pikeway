import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import WebSearchSettings from '../WebSearchSettings.vue'
import { useWebSearchSettings } from '../useWebSearchSettings'
import { pikewaySearchProviderOptions } from '../pikewaySearchProviders'
import en from '@/i18n/locales/en/admin/settings'
import zh from '@/i18n/locales/zh/admin/settings'

// PikewaySearchProviders.spec.ts checks translated choices and supplier draft persistence.
const { getConfig, saveConfig } = vi.hoisted(() => ({
  getConfig: vi.fn(),
  saveConfig: vi.fn(),
}))
vi.mock('@/api/admin', () => ({
  adminAPI: {
    settings: {
      getWebSearchEmulationConfig: getConfig,
      updateWebSearchEmulationConfig: saveConfig,
    },
    proxies: { list: vi.fn().mockResolvedValue({ items: [] }) },
  },
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }),
}))

describe('Pikeway search suppliers', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getConfig.mockResolvedValue({ enabled: true, providers: [] })
    saveConfig.mockResolvedValue(undefined)
  })

  it.each(['en', 'zh'])('exposes all keyed suppliers with %s labels', (locale) => {
    const i18n = createI18n({
      legacy: false,
      locale,
      messages: { en: { admin: en }, zh: { admin: zh } },
    })
    expect(pikewaySearchProviderOptions(i18n.global.t)).toEqual([
      { value: 'brave', label: 'Brave Search' },
      { value: 'tavily', label: 'Tavily' },
      { value: 'exa', label: 'Exa' },
      { value: 'searchapi', label: 'SearchApi' },
    ])
  })

  it.each(['exa', 'searchapi'] as const)(
    'saves a selected %s supplier with quota and proxy',
    async (supplier) => {
      let controller!: ReturnType<typeof useWebSearchSettings>
      const Host = defineComponent({
        setup() {
          controller = useWebSearchSettings()
          controller.webSearchConfig.enabled = true
          controller.addWebSearchProvider()
          return () => h(WebSearchSettings, { controller, activeGatewaySection: 'anthropic' })
        },
      })
      const wrapper = mount(Host, {
        global: {
          plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { admin: en } } })],
          stubs: { Icon: true, ProxySelector: true, BaseDialog: true },
        },
      })
      const select = wrapper.findComponent({ name: 'Select' })
      expect(select.exists()).toBe(true)
      expect(select.props('options')).toContainEqual({
        value: supplier,
        label: supplier === 'exa' ? 'Exa' : 'SearchApi',
      })
      select.vm.$emit('update:modelValue', supplier)
      await flushPromises()
      const row = controller.webSearchConfig.providers[0]!
      row.api_key = 'fixture-key'
      row.quota_limit = 25
      row.proxy_id = 7
      expect(await controller.saveWebSearchConfig()).toBe(true)
      expect(saveConfig).toHaveBeenLastCalledWith({
        enabled: true,
        providers: [
          expect.objectContaining({
            type: supplier,
            api_key: 'fixture-key',
            quota_limit: 25,
            proxy_id: 7,
          }),
        ],
      })
      getConfig.mockResolvedValueOnce({
        enabled: true,
        providers: [{ ...row, api_key: '', api_key_configured: true }],
      })
      await controller.loadWebSearchConfig()
      expect(controller.webSearchConfig.providers[0]?.type).toBe(supplier)
      expect(await controller.saveWebSearchConfig()).toBe(true)
      expect(saveConfig).toHaveBeenLastCalledWith({
        enabled: true,
        providers: [
          expect.objectContaining({ type: supplier, api_key: '', api_key_configured: true }),
        ],
      })
      wrapper.unmount()
    },
  )
})
