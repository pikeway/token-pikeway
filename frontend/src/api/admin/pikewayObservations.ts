// pikewayObservations.ts queries retained upstream attempts and defines nullable output speed observations.
import { apiClient } from '../client'
import type { WindowStats } from './providers.types'

export interface PikewayOutputTPS {
  status: string
  samples: number | null
  p5: number | null
  p10: number | null
  p50: number | null
}

export interface PikewayProviderErrorStats {
  provider_id: number
  today_failed_attempts: number | null
  total_failed_attempts: number | null
  history: Array<{ date: string; failed_attempts: number | null }>
}

export interface PikewayProviderErrors {
  status: string
  definition: string
  timezone: string
  start_time: string
  end_time: string
  stats: Record<string, PikewayProviderErrorStats>
}

export async function getPikewayProviderErrors(
  provider_ids: number[],
  days: number,
  signal?: AbortSignal,
): Promise<PikewayProviderErrors> {
  const { data } = await apiClient.post<PikewayProviderErrors>(
    '/admin/ops/pikeway/provider-errors',
    { provider_ids, days },
    { signal },
  )
  return data
}

// A failed observation is explicit null and can never inherit a success-only zero.
export async function pikewayAttachTodayErrors(
  ids: number[],
  stats: Record<string, WindowStats>,
): Promise<void> {
  const response = await getPikewayProviderErrors(ids, 1).catch(() => null)
  for (const id of ids) {
    const row = stats[String(id)]
    if (!row) continue
    row.upstream_failed_attempts = response?.stats[String(id)]?.today_failed_attempts ?? null
  }
}
