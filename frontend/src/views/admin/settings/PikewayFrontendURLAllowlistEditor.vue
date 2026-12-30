<script setup lang="ts">
// PikewayFrontendURLAllowlistEditor.vue saves approved reset-link bases independently.
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'

import en from '@/i18n/locales/en/admin/pikewayFrontendURLs'
import zh from '@/i18n/locales/zh/admin/pikewayFrontendURLs'

const { t } = useI18n({ useScope: 'local', messages: { en, zh } })
const app = useAppStore()
const draft = ref('')
const ready = ref(false)
const busy = ref(false)
const failed = ref(false)
onMounted(async () => {
  try {
    const value = await adminAPI.settings.getSettings()
    draft.value = (value.frontend_url_allowlist ?? []).join('\n')
    ready.value = true
  } catch {
    failed.value = true
  }
})
async function save() {
  busy.value = true
  failed.value = false
  try {
    const frontend_url_allowlist = draft.value
      .split('\n')
      .map((v) => v.trim())
      .filter(Boolean)
    const value = await adminAPI.settings.updateSettings({ frontend_url_allowlist })
    draft.value = (value.frontend_url_allowlist ?? frontend_url_allowlist).join('\n')
    app.showSuccess(t('saved'))
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="mt-4 space-y-2">
    <label for="pikeway-frontend-urls" class="input-label">{{ t('title') }}</label>
    <textarea
      id="pikeway-frontend-urls"
      v-model="draft"
      class="input font-mono"
      rows="3"
      :disabled="!ready || busy"
    />
    <p class="input-hint">{{ t('hint') }}</p>
    <p v-if="failed" role="alert" class="text-sm text-red-600">{{ t('failed') }}</p>
    <button
      type="button"
      class="btn btn-secondary btn-sm"
      :disabled="!ready || busy"
      @click="save"
      >{{ t('save') }}</button
    >
  </div>
</template>
