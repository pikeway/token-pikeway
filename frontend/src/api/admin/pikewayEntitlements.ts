import { apiClient } from '../client'

// pikewayEntitlements.ts sends confirmed subscription and offline payout commands.
// Callers retain the same key and payload until a definitive result is received.

export interface PikewayBulkInput {
  subscription_ids: number[]
  action: 'extend' | 'reset_quota' | 'revoke' | 'restore'
  days?: number
  daily?: boolean
  weekly?: boolean
  monthly?: boolean
  confirm: true
}

export interface PikewayBulkResult {
  success_count: number
  failed_count: number
  results: { subscription_id: number; success: boolean; reason?: string; error?: string }[]
}

export interface PikewayWithdrawalReceipt {
  ledger_id: number
  user_id: number
  amount: string
  available_quota_after: string
}

export async function pikewayBulkSubscriptions(body: PikewayBulkInput, key: string) {
  const { data } = await apiClient.post<PikewayBulkResult>(
    '/admin/subscriptions/bulk-action',
    body,
    {
      headers: { 'Idempotency-Key': key },
    },
  )
  return data
}

export async function pikewayWithdrawAffiliate(userId: number, amount: string, key: string) {
  const { data } = await apiClient.post<PikewayWithdrawalReceipt>(
    `/admin/affiliates/users/${userId}/withdraw`,
    { amount, confirm: true },
    { headers: { 'Idempotency-Key': key } },
  )
  return data
}

export async function pikewayLookupAffiliateUsers(q: string) {
  const { data } = await apiClient.get<{ id: number; email: string; username: string }[]>(
    '/admin/affiliates/users/lookup',
    { params: { q } },
  )
  return data
}

// pikewayDefinitiveFailure retains uncertain commands for transport, server,
// timeout and conflict responses; retrying them must use the original identity.
export function pikewayDefinitiveFailure(error: unknown): boolean {
  const value = error as { status?: number; response?: { status?: number } }
  const status = value?.status ?? value?.response?.status
  return (
    !!status && status >= 400 && status < 500 && status !== 408 && status !== 409 && status !== 429
  )
}
