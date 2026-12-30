<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/pikewayRiskExceptions'
import zh from '@/i18n/locales/zh/pikewayRiskExceptions'

/** PikewayRiskExceptions.vue edits shared local risk exceptions within the administrator draft. */
defineProps<{ disabled?: boolean }>()
const model = defineModel<string>({ required: true })
const { t } = useI18n({ useScope: 'local', messages: { en, zh } })
</script>

<template>
  <div class="space-y-2">
    <label class="input-label" for="pikeway-risk-exceptions">{{ t('title') }}</label>
    <textarea
      id="pikeway-risk-exceptions"
      v-model="model"
      class="input"
      rows="3"
      maxlength="16384"
      :disabled="disabled"
      aria-describedby="pikeway-risk-exceptions-hint"
    />
    <p id="pikeway-risk-exceptions-hint" class="text-xs leading-5 text-ink-muted">
      {{ t('hint') }}
    </p>
  </div>
</template>
