// PikewayGrokDiagnostics.spec.ts verifies advisory states and request ownership without mutating drafts.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import PikewayGrokDiagnostics from './PikewayGrokDiagnostics.vue'
import { pikewayGrokMappingStatus, pikewayShouldHydrateProvider } from './pikewayGrokDiagnostics'
import { pikewayCanSyncModels } from './pikewayModelSync'
import type { Provider } from '@/api/admin/providers.types'

const { getById, syncUpstreamModels } = vi.hoisted(() => ({
  getById: vi.fn(),
  syncUpstreamModels: vi.fn(),
}))
vi.mock('@/api/admin/providers', () => ({ providersAPI: { getById, syncUpstreamModels } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const observation = {
  state: 'fresh' as const,
  models: ['grok-4.5', 'Custom-ID'],
  fetched_at: '2026-12-30T00:00:00Z',
}
const provider = { id: 1, platform: 'grok', type: 'oauth' } as Provider

beforeEach(() => {
  getById.mockReset()
  syncUpstreamModels.mockReset()
  getById.mockResolvedValue({ ...provider, grok_model_diagnostics: observation })
})

describe('Grok advisory diagnostics', () => {
  it('distinguishes known absence, exact custom case, aliases, wildcards, media and historical membership', () => {
    const status = (to: string, state = 'fresh') =>
      pikewayGrokMappingStatus(
        { from: 'alias', to },
        { ...observation, state: state as typeof observation.state },
      )
    expect(status('grok-4.5')).toBe('listed')
    expect(status('grok-9')).toBe('not_listed')
    expect(status('Custom-ID')).toBe('listed')
    expect(status('custom-id')).toBe('unverifiable')
    for (const id of ['grok', 'grok-latest', 'grok-imagine-video', 'grok-*', 'Other-ID', ''])
      expect(status(id)).toBe('unverifiable')
    expect(pikewayGrokMappingStatus({ from: '*', to: 'grok-4.5' }, observation)).toBe(
      'unverifiable',
    )
    expect(status('grok-4.5', 'stale')).toBe('listed')
    expect(status('grok-9', 'stale')).toBe('unverifiable')
    for (const state of ['source_changed', 'unknown'])
      expect(status('grok-4.5', state)).toBe('unverifiable')
    expect(pikewayGrokMappingStatus({ from: 'alias', to: 'grok-4.5' }, observation, true)).toBe(
      'unverifiable',
    )
  })

  it('refreshes only diagnostics, expands details on demand and preserves current mappings', async () => {
    syncUpstreamModels.mockResolvedValue({ models: ['new-ID'] })
    const mappings = [{ from: 'draft', to: 'grok-9' }]
    const wrapper = mount(PikewayGrokDiagnostics, { props: { provider, mappings } })
    await flushPromises()
    expect(wrapper.find('[data-testid="grok-catalog-details"]').exists()).toBe(false)
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('not_listed')
    await wrapper.findAll('button')[2]!.trigger('click')
    expect(wrapper.get('[data-testid="grok-catalog-details"]').text()).toContain('Custom-ID')
    await wrapper.findAll('button')[1]!.trigger('click')
    await flushPromises()
    expect(mappings).toEqual([{ from: 'draft', to: 'grok-9' }])
    expect(wrapper.emitted('update:mappings')).toBeUndefined()
    expect(getById).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('same-account refresh does not cancel a pending sync and late account reads cannot overwrite another account', async () => {
    let resolveSync!: (value: unknown) => void
    syncUpstreamModels.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSync = resolve
        }),
    )
    const wrapper = mount(PikewayGrokDiagnostics, { props: { provider, mappings: [] } })
    await flushPromises()
    await wrapper.findAll('button')[1]!.trigger('click')
    await wrapper.setProps({ provider: { ...provider, extra: { unrelated: true } } as Provider })
    resolveSync({ models: ['new'] })
    await flushPromises()
    expect(wrapper.findAll('button')[1]!.attributes('disabled')).toBeUndefined()
    let resolveRead!: (value: unknown) => void
    getById.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveRead = resolve
        }),
    )
    await wrapper.findAll('button')[0]!.trigger('click')
    getById.mockResolvedValue({
      ...provider,
      id: 2,
      grok_model_diagnostics: { state: 'unknown', models: [] },
    })
    await wrapper.setProps({ provider: { ...provider, id: 2 } })
    await flushPromises()
    resolveRead({ grok_model_diagnostics: observation })
    await flushPromises()
    expect(wrapper.get('[data-testid="grok-catalog-state"]').text()).toContain('unknown')
    wrapper.unmount()
  })

  it('unsaved source changes disable sync and label historical evidence without touching drafts', async () => {
    const wrapper = mount(PikewayGrokDiagnostics, {
      props: { provider, mappings: [{ from: 'draft', to: 'grok-4.5' }], sourceChanged: true },
    })
    await flushPromises()
    expect(wrapper.findAll('button')[1]!.attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('unverifiable')
    expect(wrapper.findAll('button')[2]!.text()).toContain('history')
    wrapper.unmount()
  })

  it('preserves same-account Grok drafts and hydrates reopened or replaced identities', () => {
    expect(pikewayShouldHydrateProvider({ ...provider }, provider, false)).toBe(false)
    expect(pikewayShouldHydrateProvider({ ...provider }, provider, true)).toBe(true)
    expect(pikewayShouldHydrateProvider({ ...provider, id: 2 }, provider, false)).toBe(true)
  })

  it('matches sync capabilities across supported and unsupported credential variants', () => {
    expect(pikewayCanSyncModels('anthropic', 'service_account')).toBe(false)
    expect(pikewayCanSyncModels('anthropic', 'bedrock')).toBe(false)
    expect(pikewayCanSyncModels('gemini', 'service_account', { auth_mode: 'apikey' })).toBe(false)
    expect(
      pikewayCanSyncModels('gemini', 'service_account', { auth_mode: 'service_account' }),
    ).toBe(true)
    expect(pikewayCanSyncModels('gemini', 'oauth', { project_id: 'project' })).toBe(false)
    expect(pikewayCanSyncModels('gemini', 'oauth', {})).toBe(true)
    expect(pikewayCanSyncModels('qoder', 'cosy', {}, true)).toBe(false)
    expect(pikewayCanSyncModels('qoder', 'cosy')).toBe(true)
    expect(pikewayCanSyncModels('opencode', 'apikey', {}, true)).toBe(true)
    expect(pikewayCanSyncModels('grok', 'oauth')).toBe(true)
    expect(pikewayCanSyncModels('unknown', 'apikey')).toBe(false)
  })
})
