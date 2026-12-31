// pikewayModelSync.ts mirrors backend model discovery eligibility for saved credentials.
export function pikewayCanSyncModels(
  platform: string,
  type?: string,
  credentials: Record<string, unknown> = {},
  preview = false,
): boolean {
  if (preview && type !== 'apikey') return false
  if (platform === 'qoder') return !preview && (!type || type === 'cosy')
  if (platform === 'antigravity') return !preview && (!type || type === 'oauth')
  if (platform === 'anthropic') return !type || ['oauth', 'apikey'].includes(type)
  if (platform === 'gemini') {
    if (type === 'service_account') return credentials.auth_mode !== 'apikey' && !preview
    if (type === 'oauth') return !String(credentials.project_id ?? '').trim() && !preview
    return !type || type === 'apikey'
  }
  if (platform === 'grok' || platform === 'openai')
    return !type || ['oauth', 'apikey'].includes(type)
  return (
    [
      'kimi',
      'zhipu',
      'deepseek',
      'minimax',
      'jev',
      'opencode',
      'ollama_cloud',
      'command_code',
      'cline',
    ].includes(platform) &&
    (!type || type === 'apikey')
  )
}
