import { ref } from 'vue'
import type { Provider } from '@/api/admin/providers.types'
import type { ProviderFormDraft } from './providerFormDraft'

// pikewayVertex.ts owns Vertex credential draft lifecycle and write validation.
// Keys are never hydrated; an empty edit omits the key so locked storage keeps it.

export function createPikewayVertexDraft() {
  return {
    editVertexAuthMode: ref<'service_account' | 'apikey'>('service_account'), // Vertex authentication mode.
    editVertexApiKey: ref(''), // Replacement secret, never loaded from a provider response.
    vertexServiceAccountJson: ref(''), // Newly selected SA JSON for creation only.
  }
}

// resetPikewayVertexDraft clears credential material between dialog lifetimes.
export function resetPikewayVertexDraft(draft: ReturnType<typeof createPikewayVertexDraft>) {
  draft.editVertexAuthMode.value = 'service_account'
  draft.editVertexApiKey.value = ''
  draft.vertexServiceAccountJson.value = ''
}

// hydratePikewayVertexDraft reads authentication metadata without echoing secrets.
export function hydratePikewayVertexDraft(draft: ProviderFormDraft, provider: Provider) {
  resetPikewayVertexDraft(draft)
  draft.editVertexAuthMode.value =
    provider.platform === 'gemini' &&
    String(provider.credentials?.auth_mode ?? '').trim() === 'apikey'
      ? 'apikey'
      : 'service_account'
}

// applyPikewayVertexServiceAccountJSON parses uploaded identity and keeps errors secret-free.
export function applyPikewayVertexServiceAccountJSON(
  draft: ProviderFormDraft,
  raw: string,
): string | undefined {
  try {
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed))
      return 'admin.providers.vertexSaJsonInvalid'
    const project = typeof parsed.project_id === 'string' ? parsed.project_id.trim() : ''
    const email = typeof parsed.client_email === 'string' ? parsed.client_email.trim() : ''
    const key = typeof parsed.private_key === 'string' ? parsed.private_key.trim() : ''
    if (!project || !email || !key) return 'admin.providers.vertexSaJsonMissingFields'
    draft.editVertexProjectId.value = project
    draft.editVertexClientEmail.value = email
    draft.vertexServiceAccountJson.value = JSON.stringify(parsed)
  } catch {
    return 'admin.providers.vertexSaJsonInvalid'
  }
}

// buildPikewayVertexCredentials validates the active credential mode and leaves
// saved secrets out of edit payloads. Blank project IDs explicitly select Express.
export function buildPikewayVertexCredentials(
  draft: ProviderFormDraft,
  mode: 'create' | 'edit',
  provider: Provider | undefined,
  invalid: (message: string, field: string) => void,
): Record<string, unknown> | undefined {
  const fail = (key: string, field: string) => {
    invalid(key, field)
    return undefined
  }
  const credentials: Record<string, unknown> = mode === 'edit' ? { ...provider?.credentials } : {}
  const apiKeyMode = draft.form.platform === 'gemini' && draft.editVertexAuthMode.value === 'apikey'
  if (apiKeyMode) {
    const key = draft.editVertexApiKey.value.trim()
    const hasSavedKey = provider?.credentials_status
      ? provider.credentials_status.has_api_key
      : Boolean(provider?.credentials?.api_key)
    if (!key && (mode === 'create' || !hasSavedKey))
      return fail('admin.providers.pleaseEnterApiKey', 'vertex-api-key')
    credentials.auth_mode = 'apikey'
    delete credentials.api_key
    if (key) credentials.api_key = key
    delete credentials.client_email
    delete credentials.service_account_json
    delete credentials.service_account
  } else {
    if (mode === 'create') {
      const error = applyPikewayVertexServiceAccountJSON(
        draft,
        draft.vertexServiceAccountJson.value,
      )
      if (error) return fail(error, 'vertex-sa-json')
      credentials.service_account_json = draft.vertexServiceAccountJson.value
    } else {
      const status = provider?.credentials_status
      const hasSA = status
        ? status.has_service_account_json || status.has_service_account
        : Boolean(credentials.service_account_json || credentials.service_account)
      if (!hasSA) return fail('admin.providers.vertexSaJsonRequired', 'vertex-project-id')
    }
    if (!draft.editVertexProjectId.value.trim())
      return fail('admin.providers.vertexSaJsonMissingProjectId', 'vertex-project-id')
    if (!draft.editVertexClientEmail.value.trim())
      return fail('admin.providers.vertexSaJsonMissingClientEmail', 'vertex-project-id')
    credentials.client_email = draft.editVertexClientEmail.value.trim()
  }
  if (!draft.editVertexLocation.value.trim())
    return fail('admin.providers.vertexLocationRequired', 'vertex-location')
  credentials.project_id = draft.editVertexProjectId.value.trim()
  credentials.location = draft.editVertexLocation.value.trim()
  credentials.tier_id = 'vertex'
  return credentials
}
