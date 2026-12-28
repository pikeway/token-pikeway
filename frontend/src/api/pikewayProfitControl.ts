import { apiClient } from './client'

// pikewayProfitControl.ts is a Pikeway addition: the margin rule of each group. Margin and buffer
// are fractions of the customer's price.

export interface ProfitControlRule {
  enabled: boolean
  min_margin: number
  safety_buffer: number
}

export async function getProfitControlRules(): Promise<Record<string, ProfitControlRule>> {
  const { data } = await apiClient.get<{ groups: Record<string, ProfitControlRule> }>(
    '/admin/profit-control',
  )
  return data.groups ?? {}
}

export async function setProfitControlRule(
  groupId: number,
  rule: ProfitControlRule,
): Promise<void> {
  await apiClient.put(`/admin/profit-control/groups/${groupId}`, rule)
}
