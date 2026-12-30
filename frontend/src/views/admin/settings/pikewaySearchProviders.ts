import type { WebSearchProviderConfig } from '@/api/admin/settings.types'

// pikewaySearchProviders.ts supplies translated choices for keyed search services.
export function pikewaySearchProviderOptions(t: (key: string) => string) {
  return (['brave', 'tavily', 'exa', 'searchapi'] satisfies WebSearchProviderConfig['type'][]).map(
    (value) => ({ value, label: t(`admin.settings.webSearchEmulation.providerNames.${value}`) }),
  )
}
