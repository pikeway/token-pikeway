import { apiClient } from './client'

// pikewayPoolStatus.ts is a Pikeway addition: the sanitized upstream pool of each group
// and the administrator switches that go with it.

export type PoolState =
  'available' | 'busy' | 'cooling' | 'exhausted' | 'paused' | 'user_off' | 'unavailable'

export interface PoolWindow {
  name: string
  /** Model family the window covers, when the vendor meters families apart. */
  scope?: string
  scope_name?: string
  used_percent: number
  resets_at?: string
  /** The last known window has ended; no new one is known yet. */
  reset?: boolean
  /** Whole-account totals for this window; only sent for exclusive groups. */
  requests?: number
  tokens?: number
}

export interface PoolAccount {
  number: number
  /** Opaque handle for switching; only sent when the group's users may switch. */
  key?: string
  user_off?: boolean
  /** Also serves another group, so it cannot be switched off here. */
  shared?: boolean
  platform: string
  kind: 'subscription' | 'api'
  plan?: string
  state: PoolState
  reason?: string
  until?: string
  windows: PoolWindow[]
  in_use: number
  capacity: number
  waiting: number
}

export interface PoolGroup {
  id: number
  name: string
  /** Display brand of the group; may be absent. */
  brand?: string
  can_switch: boolean
  summary: { total: number; available: number; busy: number; cooling: number; unavailable: number }
  accounts: PoolAccount[]
}

export interface PoolGroupOption {
  id: number
  name: string
  /** Display brand of the group; may be absent. */
  brand?: string
  visible: boolean
  user_switch: boolean
  exclusive: boolean
}

export async function getPoolStatus(): Promise<PoolGroup[]> {
  const { data } = await apiClient.get<{ groups: PoolGroup[] }>('/pool-status')
  return data.groups ?? []
}

export async function getPoolStatusConfig(): Promise<PoolGroupOption[]> {
  const { data } = await apiClient.get<{ groups: PoolGroupOption[] }>('/admin/pool-status/config')
  return data.groups ?? []
}

export async function setPoolGroupVisible(groupId: number, visible: boolean): Promise<void> {
  await apiClient.put(`/admin/pool-status/groups/${groupId}`, { visible })
}

export async function setPoolGroupUserSwitch(groupId: number, allowed: boolean): Promise<void> {
  await apiClient.put(`/admin/pool-status/groups/${groupId}/user-switch`, { allowed })
}

/** Undoes a customer's switch. */
export async function restorePoolAccount(accountId: number): Promise<void> {
  await apiClient.post(`/admin/pool-status/accounts/${accountId}/restore`)
}

export async function switchPoolAccount(
  groupId: number,
  key: string,
  enabled: boolean,
): Promise<void> {
  await apiClient.put(`/pool-status/groups/${groupId}/accounts/${key}`, { enabled })
}
