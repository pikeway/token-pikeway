import { apiClient } from './client'

// pikewayConversations.ts is a Pikeway addition: the administrators' conversation log.

export interface ConversationRow {
  id: number
  created_at: string
  user_id: number
  user_email: string
  api_key_id: number
  api_key_name: string
  provider_id: number
  provider_name: string
  request_id: string
  conversation: string
  protocol: string
  path: string
  model: string
  ip: string
  user_agent: string
  status: number
  duration_ms: number
  message_count: number
  preview: string
}

export interface ConversationDetail extends ConversationRow {
  request_headers: Record<string, string[]> | null
  outbound_attempts: unknown | null
  request: unknown
  response: string
}

export interface ConversationQuery {
  user_id?: number
  provider_id?: number
  conversation?: string
  q?: string
  from?: string
  to?: string
  before_id?: number
  latest?: 1
  limit?: number
}

export async function listConversations(params: ConversationQuery): Promise<ConversationRow[]> {
  const { data } = await apiClient.get<{ items: ConversationRow[] }>('/admin/conversations', {
    params,
  })
  return data.items ?? []
}

export async function getConversation(id: number): Promise<ConversationDetail> {
  const { data } = await apiClient.get<ConversationDetail>(`/admin/conversations/${id}`)
  return data
}

export interface ConversationSettings {
  enabled: boolean
  retention_days: number
  max_gb: number
}

export interface ConversationStatus extends ConversationSettings {
  usage: { requests: number; bytes: number; oldest?: string }
  full: boolean // Recording is paused: one day alone exceeds max_gb.
}

export async function getConversationSettings(): Promise<ConversationStatus> {
  const { data } = await apiClient.get<ConversationStatus>('/admin/conversations/settings')
  return data
}

export async function saveConversationSettings(settings: ConversationSettings): Promise<void> {
  await apiClient.put('/admin/conversations/settings', settings)
}
