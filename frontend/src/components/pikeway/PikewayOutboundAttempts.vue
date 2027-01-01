<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Disclosure from '@/components/common/Disclosure.vue'

// PikewayOutboundAttempts.vue exposes allowlisted dispatch metadata separately from inbound headers.
defineProps<{ attempts: unknown | null }>()
const { t } = useI18n()
</script>

<template>
  <Disclosure v-if="attempts" summary-class="text-sm">
    <template #summary>{{ t('conversations.outboundAttempts') }}</template>
    <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{
      t('conversations.outboundNote')
    }}</p>
    <pre
      class="mt-2 max-h-96 overflow-auto whitespace-pre-wrap break-all rounded-control bg-surface-subtle p-3 font-mono text-xs"
      >{{ JSON.stringify(attempts, null, 2) }}</pre>
  </Disclosure>
</template>
