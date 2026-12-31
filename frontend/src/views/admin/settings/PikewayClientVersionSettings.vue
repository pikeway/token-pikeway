<template>
  <SettingsCard
    :title="t('pikewayClientVersion.title')"
    :description="t('pikewayClientVersion.description')"
  >
    <ContentSkeleton v-if="loading" variant="form" :rows="3" />
    <SettingsSection v-else>
      <SettingsNotice v-if="error" tone="warning">{{ error }}</SettingsNotice>
      <SettingToggleRow
        id="pikeway-client-version-auto"
        v-model="enabled"
        :disabled="saving || !loaded"
        :label="t('pikewayClientVersion.auto')"
        :hint="t('pikewayClientVersion.autoHint')"
      />
      <SettingRow
        id="pikeway-client-version-manual"
        field
        label-for="pikeway-client-version-manual"
        :label="t('pikewayClientVersion.manual')"
        :hint="t('pikewayClientVersion.manualHint')"
      >
        <input
          id="pikeway-client-version-manual"
          v-model="manual"
          class="input font-mono text-sm"
          :disabled="saving || !loaded"
          type="text"
        />
      </SettingRow>
      <SettingRow id="pikeway-client-version-synced" :label="t('pikewayClientVersion.synced')">
        <span class="font-mono text-sm">{{ synced || '—' }}</span>
      </SettingRow>
      <SettingRow
        id="pikeway-client-version-effective"
        :label="t('pikewayClientVersion.effective')"
      >
        <span class="font-mono text-sm">{{ effective || '—' }}</span>
      </SettingRow>
    </SettingsSection>
  </SettingsCard>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getPikewayClientVersion,
  updatePikewayClientVersion,
} from '@/api/admin/pikewayClientVersion'
import { useSettingsSaveTarget } from '@/composables/useSettingsSaveRegistry'
import { extractApiErrorMessage } from '@/utils/apiError'
import ContentSkeleton from '@/components/common/ContentSkeleton.vue'
import SettingsCard from '@/components/common/settings/SettingsCard.vue'
import SettingsSection from '@/components/common/settings/SettingsSection.vue'
import SettingsNotice from '@/components/common/settings/SettingsNotice.vue'
import SettingRow from '@/components/common/settings/SettingRow.vue'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'

/** PikewayClientVersionSettings.vue edits client release settings through the page save registry. */
const { t } = useI18n()
const loading = ref(true)
const loaded = ref(false)
const saving = ref(false)
const error = ref('')
const manual = ref('')
const enabled = ref(true)
const synced = ref('')
const effective = ref('')
const clean = ref('')
const draft = computed(() => JSON.stringify([manual.value, enabled.value]))
const dirty = computed(() => loaded.value && !loading.value && draft.value !== clean.value)

async function load() {
  try {
    const value = await getPikewayClientVersion()
    loaded.value = true
    manual.value = value.claude_code_client_version
    enabled.value = value.claude_code_version_auto_sync_enabled
    synced.value = value.claude_code_client_version_synced
    effective.value = value.effective_version
    clean.value = draft.value
    error.value = ''
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, t('pikewayClientVersion.loadError'))
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!loaded.value) return false
  saving.value = true
  try {
    const value = await updatePikewayClientVersion({
      claude_code_client_version: manual.value.trim(),
      claude_code_version_auto_sync_enabled: enabled.value,
    })
    manual.value = value.claude_code_client_version
    enabled.value = value.claude_code_version_auto_sync_enabled
    synced.value = value.claude_code_client_version_synced
    effective.value = value.effective_version
    clean.value = draft.value
    error.value = ''
    return true
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, t('pikewayClientVersion.saveError'))
    return false
  } finally {
    saving.value = false
  }
}

useSettingsSaveTarget('pikeway-client-version', { dirty, save, discard: load })
onMounted(load)
</script>
