<template>
  <!-- Vertex Service Account -->
  <div v-if="mode === 'create'" class="space-y-4">
    <div v-if="draft.form.platform === 'gemini'">
      <label for="create-vertex-auth-mode" class="input-label">{{
        t('admin.providers.vertexAuthMode')
      }}</label>
      <Select
        id="create-vertex-auth-mode"
        v-model="editVertexAuthMode"
        :options="[
          { value: 'service_account', label: t('admin.providers.vertexSaJsonLabel') },
          { value: 'apikey', label: 'API Key' },
        ]"
      />
    </div>
    <div
      v-if="draft.form.platform === 'gemini' && editVertexAuthMode === 'apikey'"
      data-provider-field="vertex-api-key"
    >
      <label for="create-vertex-api-key" class="input-label">API Key</label>
      <input
        id="create-vertex-api-key"
        v-model="editVertexApiKey"
        type="password"
        class="input font-mono"
        autocomplete="new-password"
      />
      <p class="input-hint">{{ t('admin.providers.vertexApiKeyHint') }}</p>
    </div>
    <div v-else data-provider-field="vertex-sa-json">
      <span class="input-label">{{ t('admin.providers.vertexSaJsonLabel') }}</span>
      <input
        ref="vertexServiceAccountFileInput"
        type="file"
        accept="application/json,.json"
        class="hidden"
        @change="handleVertexServiceAccountFile"
      />
      <div
        :class="[
          'rounded-control border-2 border-dashed px-4 py-4 transition-colors',
          vertexServiceAccountDragActive
            ? 'border-gray-900 bg-surface-strong dark:border-dark-300'
            : 'control-surface bg-surface-subtle',
        ]"
        @dragenter.prevent="vertexServiceAccountDragActive = true"
        @dragover.prevent="vertexServiceAccountDragActive = true"
        @dragleave.prevent="vertexServiceAccountDragActive = false"
        @drop.prevent="handleVertexServiceAccountDrop"
      >
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0">
            <div class="flex items-center gap-2 text-sm font-medium text-ink-ui">
              <Icon name="upload" size="sm" />
              <span>{{
                editVertexClientEmail
                  ? t('admin.providers.vertexSaJsonLoaded')
                  : t('admin.providers.vertexSaJsonDrop')
              }}</span>
            </div>
            <p class="input-hint">
              {{
                editVertexClientEmail
                  ? t('admin.providers.vertexSaJsonKeyHidden')
                  : t('admin.providers.vertexSaJsonDropHint')
              }}
            </p>
          </div>
          <button
            type="button"
            class="btn btn-secondary shrink-0"
            @click="vertexServiceAccountFileInput?.click()"
          >
            <Icon name="upload" size="sm" />
            {{ t('admin.providers.vertexSaJsonSelectBtn') }}
          </button>
        </div>
        <div
          v-if="editVertexClientEmail"
          class="mt-3 rounded-control border border-gray-200 bg-surface px-3 py-2 text-xs text-gray-700 dark:border-dark-600 dark:text-gray-300"
        >
          <div class="truncate">
            {{ t('admin.providers.vertexProjectId') }}:
            <span class="font-mono">{{ editVertexProjectId }}</span>
          </div>
          <div class="truncate">
            {{ t('admin.providers.vertexClientEmail') }}:
            <span class="font-mono">{{ editVertexClientEmail }}</span>
          </div>
        </div>
      </div>
      <p class="input-hint">{{ t('admin.providers.vertexSaJsonUploadHint') }}</p>
    </div>

    <div class="grid gap-4 md:grid-cols-2">
      <div>
        <label for="create-vertex-project-id" class="input-label">{{
          t('admin.providers.vertexProjectId')
        }}</label>
        <input
          id="create-vertex-project-id"
          v-model="editVertexProjectId"
          type="text"
          class="input font-mono"
          :readonly="draft.form.platform !== 'gemini' || editVertexAuthMode !== 'apikey'"
          :placeholder="
            t(
              editVertexAuthMode === 'apikey'
                ? 'admin.providers.vertexApiKeyProjectPlaceholder'
                : 'admin.providers.vertexProjectIdPlaceholder',
            )
          "
        />
      </div>
      <div data-provider-field="vertex-location">
        <label for="create-vertex-location" class="input-label">{{
          t('admin.providers.vertexLocation')
        }}</label>
        <Select
          id="create-vertex-location"
          v-model="editVertexLocation"
          :options="vertexLocationOptions"
          class="font-mono"
          searchable
        />
        <p class="input-hint">{{ t('admin.providers.vertexLocationHint') }}</p>
      </div>
    </div>
  </div>

  <!-- Vertex Service Account -->
  <div v-else class="grid gap-4 md:grid-cols-2">
    <div v-if="isVertexAPIKeyMode" class="md:col-span-2" data-provider-field="vertex-api-key">
      <label for="edit-vertex-api-key" class="input-label">API Key</label>
      <input
        id="edit-vertex-api-key"
        v-model="editVertexApiKey"
        type="password"
        class="input font-mono"
        autocomplete="new-password"
        :placeholder="t('admin.providers.vertexApiKeyEditHint')"
      />
      <p class="input-hint">{{ t('admin.providers.vertexApiKeyEditHint') }}</p>
    </div>
    <div data-provider-field="vertex-project-id">
      <label for="edit-vertex-project-id" class="input-label">{{
        t('admin.providers.vertexProjectId')
      }}</label>
      <input
        id="edit-vertex-project-id"
        v-model="editVertexProjectId"
        type="text"
        class="input font-mono"
        :readonly="!isVertexAPIKeyMode"
        :placeholder="
          t(
            isVertexAPIKeyMode
              ? 'admin.providers.vertexApiKeyProjectPlaceholder'
              : 'admin.providers.vertexProjectIdPlaceholder',
          )
        "
      />
      <p class="input-hint">{{
        t(
          isVertexAPIKeyMode
            ? 'admin.providers.vertexApiKeyHint'
            : 'admin.providers.vertexSaJsonEditHint',
        )
      }}</p>
    </div>
    <div data-provider-field="vertex-location">
      <label for="edit-vertex-location" class="input-label">{{
        t('admin.providers.vertexLocation')
      }}</label>
      <Select
        id="edit-vertex-location"
        v-model="editVertexLocation"
        :options="vertexLocationOptions"
        class="font-mono"
        searchable
      />
      <p class="input-hint">{{ t('admin.providers.vertexLocationHint') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import { VERTEX_LOCATION_OPTIONS, groupedProviderSelectOptions } from '@/constants/provider'
import type { ProviderFormDraft } from './providerFormDraft'
import { applyPikewayVertexServiceAccountJSON } from './pikewayVertex'

// PikewayVertexCredentials.vue owns Vertex authentication fields and SA file input.
const props = defineProps<{ draft: ProviderFormDraft; mode: 'create' | 'edit' }>()
const emit = defineEmits<{ invalid: [message: string, field: string] }>()
const { t } = useI18n()
const {
  editVertexAuthMode,
  editVertexApiKey,
  editVertexProjectId,
  editVertexClientEmail,
  editVertexLocation,
} = props.draft
const vertexServiceAccountFileInput = ref<HTMLInputElement | null>(null)
const vertexServiceAccountDragActive = ref(false)
const vertexLocationOptions = groupedProviderSelectOptions(VERTEX_LOCATION_OPTIONS)
const isVertexAPIKeyMode = computed(
  () => props.draft.form.platform === 'gemini' && editVertexAuthMode.value === 'apikey',
)

// readServiceAccount accepts file text and reports safe field errors to the dialog.
async function readServiceAccount(file?: File) {
  if (!file) return
  try {
    const error = applyPikewayVertexServiceAccountJSON(props.draft, await file.text())
    if (error) emit('invalid', t(error), 'vertex-sa-json')
  } catch {
    emit('invalid', t('admin.providers.vertexSaJsonInvalid'), 'vertex-sa-json')
  }
}

// handleVertexServiceAccountFile consumes the selected JSON and clears the file input.
async function handleVertexServiceAccountFile(event: Event) {
  const input = event.target as HTMLInputElement
  await readServiceAccount(input.files?.[0])
  input.value = ''
}

// handleVertexServiceAccountDrop clears drag state before parsing a dropped file.
async function handleVertexServiceAccountDrop(event: DragEvent) {
  vertexServiceAccountDragActive.value = false
  await readServiceAccount(event.dataTransfer?.files[0])
}
</script>
