import { apiClient } from './client'

// pikewayAntigravityGate.ts is a Pikeway addition: groups reserved for the Antigravity client.

export type AntigravityGateMode = 'off' | 'log' | 'block'

export async function getAntigravityGateModes(): Promise<Record<string, AntigravityGateMode>> {
  const { data } = await apiClient.get<{ modes: Record<string, AntigravityGateMode> }>(
    '/admin/antigravity-gate',
  )
  return data.modes ?? {}
}

export async function setAntigravityGateMode(
  groupId: number,
  mode: AntigravityGateMode,
): Promise<void> {
  await apiClient.put(`/admin/antigravity-gate/groups/${groupId}`, { mode })
}
