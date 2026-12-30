<script setup lang="ts">
// PikewayProviderFailuresCell.vue preserves null attempts as unknown in daily totals.
import { useI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/admin/pikewayObservations'
import zh from '@/i18n/locales/zh/admin/pikewayObservations'

defineProps<{ count?: number | null }>()
const { t } = useI18n({ useScope: 'local', messages: { en, zh } })
</script>

<template>
  <div class="flex items-center gap-1 text-xs" :title="t('failuresHint')">
    <span class="text-gray-500 dark:text-gray-400">{{ t('failures') }}:</span>
    <span class="font-medium text-gray-700 dark:text-gray-300">{{
      count == null ? '—' : count.toLocaleString()
    }}</span>
  </div>
</template>
