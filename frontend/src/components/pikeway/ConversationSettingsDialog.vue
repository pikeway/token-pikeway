<template>
  <BaseDialog :show="show" :title="t('conversations.settings')" @close="emit('close')">
    <form id="conversation-settings" class="space-y-5 py-2" @submit.prevent="save">
      <div class="flex items-center justify-between gap-4">
        <div>
          <p class="text-sm font-medium text-gray-900 dark:text-white">{{
            t('conversations.settingsEnabled')
          }}</p>
          <p class="input-hint">{{ t('conversations.settingsEnabledHint') }}</p>
        </div>
        <Toggle v-model="form.enabled" :aria-label="t('conversations.settingsEnabled')" />
      </div>
      <div class="grid gap-4 sm:grid-cols-2">
        <label class="block">
          <span class="input-label">{{ t('conversations.settingsDays') }}</span>
          <input
            v-model.number="form.retention_days"
            type="number"
            min="1"
            max="3650"
            required
            class="input"
          />
          <span class="input-hint">{{ t('conversations.settingsDaysHint') }}</span>
        </label>
        <label class="block">
          <span class="input-label">{{ t('conversations.settingsSize') }}</span>
          <input
            v-model.number="form.max_gb"
            type="number"
            min="1"
            max="10000"
            required
            class="input"
          />
          <span class="input-hint">{{ t('conversations.settingsSizeHint') }}</span>
        </label>
      </div>
      <p v-if="status" class="text-sm text-gray-500 dark:text-gray-400">{{
        t('conversations.settingsUsage', {
          n: status.usage.requests,
          size: formatBytes(status.usage.bytes),
        })
      }}</p>
    </form>
    <template #footer>
      <button type="button" class="btn btn-secondary" @click="emit('close')">{{
        t('common.cancel')
      }}</button>
      <button
        type="submit"
        form="conversation-settings"
        class="btn btn-primary"
        :disabled="saving"
        >{{ t('common.save') }}</button
      >
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  saveConversationSettings,
  type ConversationSettings,
  type ConversationStatus,
} from '@/api/pikewayConversations'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatBytes } from '@/utils/format'

// ConversationSettingsDialog.vue is a Pikeway addition: whether conversations are
// recorded, how long they are kept and how much space they may take.

const props = defineProps<{ show: boolean; status: ConversationStatus | null }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const { t } = useI18n()
const appStore = useAppStore()
const saving = ref(false)
const form = reactive<ConversationSettings>({ enabled: false, retention_days: 14, max_gb: 20 })

// Each opening starts from what the server has, not from an abandoned edit.
watch(
  () => props.show,
  (show) => {
    if (!show || !props.status) return
    form.enabled = props.status.enabled
    form.retention_days = props.status.retention_days
    form.max_gb = props.status.max_gb
  },
)

async function save() {
  saving.value = true
  try {
    await saveConversationSettings({ ...form })
    appStore.showSuccess(t('conversations.settingsSaved'))
    emit('saved')
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    saving.value = false
  }
}
</script>
