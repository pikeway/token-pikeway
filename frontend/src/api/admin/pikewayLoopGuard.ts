import apiClient from '../client'

/** pikewayLoopGuard.ts reads and changes the switch that stops looping replies and repeated tool calls. */
export interface PikewayLoopGuard {
  enabled: boolean
}

export async function getPikewayLoopGuard(): Promise<PikewayLoopGuard> {
  const { data } = await apiClient.get<PikewayLoopGuard>('/admin/loop-guard')
  return data
}

export async function updatePikewayLoopGuard(enabled: boolean): Promise<PikewayLoopGuard> {
  const { data } = await apiClient.put<PikewayLoopGuard>('/admin/loop-guard', { enabled })
  return data
}
