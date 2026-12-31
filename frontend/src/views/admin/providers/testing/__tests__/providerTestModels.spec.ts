import { beforeEach, describe, expect, it, vi } from 'vitest'

import { loadProviderTestModels } from '../providerTestModels'

// providerTestModels.spec.ts checks which catalog the test pickers offer: the
// configured one, or the live upstream one for OpenAI without a whitelist.

const { getAvailableModels, syncUpstreamModels } = vi.hoisted(() => ({
  getAvailableModels: vi.fn(),
  syncUpstreamModels: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: { providers: { getAvailableModels, syncUpstreamModels } },
}))

const model = (id: string, name = id) => ({
  id,
  type: 'model',
  display_name: name,
  created_at: '',
})
const provider = (credentials = {}, platform = 'openai') =>
  ({ id: 7, platform, credentials }) as Parameters<typeof loadProviderTestModels>[0]
const ids = async (value: ReturnType<typeof provider>) =>
  (await loadProviderTestModels(value)).map((entry) => entry.id)

describe('loadProviderTestModels', () => {
  beforeEach(() => {
    getAvailableModels.mockReset().mockResolvedValue([model('gpt-6', 'GPT-6'), model('gpt-old')])
    syncUpstreamModels.mockReset().mockResolvedValue({ models: ['gpt-6', 'gpt-new'] })
  })

  it('lists upstream models and mapped names, keeping catalog display names', async () => {
    const models = await loadProviderTestModels(
      provider({ model_mapping: { alias: 'gpt-6', 'gpt-*': 'gpt-6' } }),
    )
    expect(models).toEqual([model('gpt-6', 'GPT-6'), model('gpt-new'), model('alias')])
  })

  it('keeps the configured list when the upstream query fails or is empty', async () => {
    syncUpstreamModels.mockRejectedValueOnce(new Error('offline'))
    expect(await ids(provider())).toEqual(['gpt-6', 'gpt-old'])
    syncUpstreamModels.mockResolvedValueOnce({ models: [] })
    expect(await ids(provider())).toEqual(['gpt-6', 'gpt-old'])
  })

  it('does not query the upstream for a whitelist or another platform', async () => {
    expect(await ids(provider({ model_whitelist: ['gpt-6'] }))).toEqual(['gpt-6', 'gpt-old'])
    expect(await ids(provider({}, 'gemini'))).toEqual(['gpt-6', 'gpt-old'])
    expect(syncUpstreamModels).not.toHaveBeenCalled()
  })
})
