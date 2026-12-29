import { apiClient } from './client'

// pikewayPlatformQuota.ts is a Pikeway addition: what one user may spend per provider platform.
// A limit of null means none, 0 blocks the platform.

export interface PlatformQuota {
  daily_limit_usd: number | null
  weekly_limit_usd: number | null
  monthly_limit_usd: number | null
}

export interface PlatformQuotaRow extends PlatformQuota {
  platform: string
  daily_usage_usd: number
  weekly_usage_usd: number
  monthly_usage_usd: number
}

export async function getPlatformQuotas(userId: number): Promise<PlatformQuotaRow[]> {
  const { data } = await apiClient.get<{ platforms: PlatformQuotaRow[] }>(
    `/admin/platform-quotas/users/${userId}`,
  )
  return data.platforms ?? []
}

export async function setPlatformQuotas(
  userId: number,
  quotas: Record<string, PlatformQuota>,
): Promise<void> {
  await apiClient.put(`/admin/platform-quotas/users/${userId}`, { quotas })
}
