import type { ProviderType } from '@/api/admin/providers.types'

// providerQuota.ts decides which provider types offer spending limits in the admin forms and
// tables, matching the types whose usage the backend settles against a quota.

// supportsProviderQuota reports whether providers of a type can have spending limits.
export function supportsProviderQuota(type: ProviderType | undefined): boolean {
  return type === 'apikey' || type === 'bedrock' || type === 'service_account'
}
