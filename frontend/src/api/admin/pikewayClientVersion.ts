import apiClient from '../client'

/** pikewayClientVersion.ts reads and updates administrator client release controls. */
export interface PikewayClientVersion {
  claude_code_client_version: string
  claude_code_client_version_synced: string
  claude_code_version_auto_sync_enabled: boolean
  effective_version: string
}

export async function getPikewayClientVersion(): Promise<PikewayClientVersion> {
  const { data } = await apiClient.get<PikewayClientVersion>('/admin/client-version/claude')
  return data
}

export async function updatePikewayClientVersion(
  input: Pick<
    PikewayClientVersion,
    'claude_code_client_version' | 'claude_code_version_auto_sync_enabled'
  >,
): Promise<PikewayClientVersion> {
  const { data } = await apiClient.put<PikewayClientVersion>('/admin/client-version/claude', input)
  return data
}
