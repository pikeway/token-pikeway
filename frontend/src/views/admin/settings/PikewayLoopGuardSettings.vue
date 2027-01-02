<template>
  <SettingsCard
    :title="t('pikewayLoopGuard.title')"
    :description="t('pikewayLoopGuard.description')"
  >
    <ContentSkeleton v-if="loading" variant="form" :rows="1" />
    <SettingsSection v-else>
      <SettingsNotice v-if="error" tone="warning">{{ error }}</SettingsNotice>
      <SettingToggleRow
        id="pikeway-loop-guard"
        v-model="enabled"
        :disabled="saving || !loaded"
        :label="t('pikewayLoopGuard.label')"
        :hint="t('pikewayLoopGuard.hint')"
      />
    </SettingsSection>
  </SettingsCard>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getPikewayLoopGuard, updatePikewayLoopGuard } from '@/api/admin/pikewayLoopGuard'
import { useSettingsSaveTarget } from '@/composables/useSettingsSaveRegistry'
import { extractApiErrorMessage } from '@/utils/apiError'
import ContentSkeleton from '@/components/common/ContentSkeleton.vue'
import SettingsCard from '@/components/common/settings/SettingsCard.vue'
import SettingsSection from '@/components/common/settings/SettingsSection.vue'
import SettingsNotice from '@/components/common/settings/SettingsNotice.vue'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'

/** PikewayLoopGuardSettings.vue edits the loop check switch through the page save registry. */
const { t } = useI18n()
const loading = ref(true)
const loaded = ref(false)
const saving = ref(false)
const error = ref('')
const enabled = ref(true)
const clean = ref(true)
const dirty = computed(() => loaded.value && enabled.value !== clean.value)

async function load() {
  try {
    const value = await getPikewayLoopGuard()
    enabled.value = clean.value = value.enabled
    loaded.value = true
    error.value = ''
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, t('pikewayLoopGuard.loadError'))
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!loaded.value) return false
  saving.value = true
  try {
    const value = await updatePikewayLoopGuard(enabled.value)
    enabled.value = clean.value = value.enabled
    error.value = ''
    return true
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, t('pikewayLoopGuard.saveError'))
    return false
  } finally {
    saving.value = false
  }
}

useSettingsSaveTarget('pikeway-loop-guard', { dirty, save, discard: load })
onMounted(load)
</script>
