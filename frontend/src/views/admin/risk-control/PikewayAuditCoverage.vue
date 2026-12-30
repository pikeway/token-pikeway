<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { PikewayModerationMeta } from '@/api/admin/pikewayModeration'

/** PikewayAuditCoverage.vue labels independent text judgments and missing image coverage. */
defineProps<{ meta?: PikewayModerationMeta }>()
const { t } = useI18n()
</script>

<template>
  <p v-if="meta" class="mt-2 text-sm text-gray-600 dark:text-gray-300" role="note">
    {{ meta.engine }} · {{ meta.model || '—' }} · {{ meta.rules_version || '—' }}
    <strong v-if="meta.skipped_images" class="text-amber-700 dark:text-amber-300">
      {{ t('admin.riskControl.pikewayUnauditedImages', { count: meta.skipped_images }) }}
    </strong>
  </p>
</template>
