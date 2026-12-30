<template>
  <div
    v-if="responseModel && responseModel !== model"
    data-testid="response-model"
    class="break-all text-xs text-gray-500 dark:text-gray-400"
    :title="t('responseModel')"
  >
    <span class="mr-1">↳</span>{{ responseModel }}
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { pikewayResponseModelMessages } from './pikewayResponseModelMessages'

// PikewayResponseModel.vue renders the final model disclosed by the server beside
// the requested identity, omitting absent and redundant values.

defineProps<{
  model: string // Client-facing requested model.
  responseModel?: string | null // Optional final model permitted by group policy.
}>()
// t resolves component-local copy in the current application language.
const { t } = useI18n({ useScope: 'local', messages: pikewayResponseModelMessages })
</script>
