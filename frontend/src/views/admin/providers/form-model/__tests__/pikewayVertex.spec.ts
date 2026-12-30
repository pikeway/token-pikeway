import { defineComponent } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/admin/providers.types'
import PikewayVertexCredentials from '../PikewayVertexCredentials.vue'
import { createProviderFormDraft, resetPlatformScopedDraft } from '../providerFormDraft'
import { buildPikewayVertexCredentials, hydratePikewayVertexDraft } from '../pikewayVertex'

// pikewayVertex.spec.ts checks rendered credential controls and submitted Vertex payloads.
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const SelectStub = defineComponent({
  props: ['modelValue', 'options'], // Shared selector values and available choices.
  emits: ['update:modelValue'],
  template:
    '<select :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="option in options" :value="option.value">{{ option.label }}</option></select>',
})

// mountVertex creates a field component and draft with optional saved credentials.
function mountVertex(mode: 'create' | 'edit', provider?: Provider) {
  const draft = createProviderFormDraft(mode)
  draft.form.platform = provider?.platform ?? 'gemini'
  if (provider) {
    hydratePikewayVertexDraft(draft, provider)
    draft.editVertexProjectId.value = String(provider.credentials.project_id ?? '')
    draft.editVertexLocation.value = String(provider.credentials.location ?? 'us-central1')
  }
  const wrapper = mount(PikewayVertexCredentials, {
    props: { draft, mode },
    global: { stubs: { Select: SelectStub, Icon: true } },
  })
  return { wrapper, draft }
}

// savedVertex supplies a redacted Gemini Vertex key response for editing.
function savedVertex(hasKey = true): Provider {
  return {
    platform: 'gemini',
    type: 'service_account',
    credentials: { auth_mode: 'apikey', project_id: 'old-project', location: 'us-central1' },
    credentials_status: { has_api_key: hasKey },
  } as Provider
}

describe('Pikeway Vertex credentials', () => {
  it.each(['', 'regional-project'])('creates key credentials for project %s', async (project) => {
    const { wrapper, draft } = mountVertex('create')
    await wrapper.get('#create-vertex-auth-mode').setValue('apikey')
    await wrapper.get('#create-vertex-api-key').setValue(' vertex-key ')
    await wrapper.get('#create-vertex-project-id').setValue(project)
    expect(wrapper.find('[data-provider-field="vertex-sa-json"]').exists()).toBe(false)
    const invalid = vi.fn()
    const credentials = buildPikewayVertexCredentials(draft, 'create', undefined, invalid)
    expect(credentials).toMatchObject({
      auth_mode: 'apikey',
      api_key: 'vertex-key',
      project_id: project,
      tier_id: 'vertex',
    })
    expect(credentials).not.toHaveProperty('service_account_json')
    expect(invalid).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it.each(['', 'new-key'])('keeps or rotates a redacted key with input %s', async (key) => {
    const provider = savedVertex()
    const { wrapper, draft } = mountVertex('edit', provider)
    expect((wrapper.get('#edit-vertex-api-key').element as HTMLInputElement).value).toBe('')
    await wrapper.get('#edit-vertex-project-id').setValue('')
    await wrapper.get('#edit-vertex-api-key').setValue(key)
    const credentials = buildPikewayVertexCredentials(draft, 'edit', provider, vi.fn())
    expect(credentials).toMatchObject({ auth_mode: 'apikey', project_id: '' })
    if (key) expect(credentials?.api_key).toBe(key)
    else expect(credentials).not.toHaveProperty('api_key')
    wrapper.unmount()
  })

  it('rejects empty new and missing saved keys', async () => {
    const { wrapper, draft } = mountVertex('create')
    await wrapper.get('#create-vertex-auth-mode').setValue('apikey')
    await wrapper.get('#create-vertex-api-key').setValue('  ')
    const invalid = vi.fn()
    expect(buildPikewayVertexCredentials(draft, 'create', undefined, invalid)).toBeUndefined()
    expect(
      buildPikewayVertexCredentials(draft, 'edit', savedVertex(false), invalid),
    ).toBeUndefined()
    expect(invalid).toHaveBeenCalledWith('admin.providers.pleaseEnterApiKey', 'vertex-api-key')
    wrapper.unmount()
  })

  it('keeps Anthropic restricted to SA JSON', () => {
    const { wrapper, draft } = mountVertex('create')
    draft.form.platform = 'anthropic'
    draft.editVertexAuthMode.value = 'apikey'
    draft.editVertexApiKey.value = 'unused-key'
    expect(buildPikewayVertexCredentials(draft, 'create', undefined, vi.fn())).toBeUndefined()
    wrapper.unmount()
  })

  it('clears secret draft state when hydration or platform reset occurs', () => {
    const { wrapper, draft } = mountVertex('edit', savedVertex())
    draft.editVertexApiKey.value = 'temporary-key'
    hydratePikewayVertexDraft(draft, savedVertex())
    expect(draft.editVertexApiKey.value).toBe('')
    draft.editVertexApiKey.value = 'temporary-key'
    resetPlatformScopedDraft(draft, 'anthropic')
    expect(draft.editVertexApiKey.value).toBe('')
    expect(draft.editVertexAuthMode.value).toBe('service_account')
    wrapper.unmount()
  })
})
