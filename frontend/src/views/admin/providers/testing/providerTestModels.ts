import { adminAPI } from '@/api/admin'
import type { Provider } from '@/api/admin/providers.types'
import type { ClaudeModel } from '@/api/models.types'

// providerTestModels.ts chooses the models that provider tests can select. It
// asks the upstream only when the built-in catalog may not match the account.

/** LIVE_CATALOG_TIMEOUT_MS bounds the upstream query so a slow upstream cannot hold the picker. */
const LIVE_CATALOG_TIMEOUT_MS = 10_000

/** concreteNames returns the configured names that identify one model. */
const concreteNames = (names: string[]) => names.filter((name) => name && !name.includes('*'))

/**
 * loadProviderTestModels returns the models offered by the test pickers.
 * An OpenAI provider without a model whitelist lists what its upstream reports
 * together with its own mapped names, because the built-in catalog can contain
 * models that the account does not have. The configured catalog remains the
 * answer for a whitelist, and whenever the upstream query fails or is empty.
 */
export async function loadProviderTestModels(
  provider: Pick<Provider, 'id' | 'platform' | 'credentials'>,
): Promise<ClaudeModel[]> {
  const configured = await adminAPI.providers.getAvailableModels(provider.id)
  const whitelist = provider.credentials?.model_whitelist
  if (provider.platform !== 'openai' || (Array.isArray(whitelist) && whitelist.length > 0)) {
    return configured
  }
  let live: string[]
  try {
    const result = await adminAPI.providers.syncUpstreamModels(
      provider.id,
      AbortSignal.timeout(LIVE_CATALOG_TIMEOUT_MS),
    )
    live = concreteNames(result.models ?? [])
  } catch {
    return configured
  }
  if (live.length === 0) return configured

  const mapped = concreteNames(Object.keys(provider.credentials?.model_mapping ?? {}))
  const known = new Map(configured.map((model) => [model.id, model]))
  return [...new Set([...live, ...mapped])].map(
    (id) => known.get(id) ?? { id, type: 'model', display_name: id, created_at: '' },
  )
}
