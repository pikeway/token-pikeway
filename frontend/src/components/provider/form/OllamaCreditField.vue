<template>
  <div data-provider-field="ollama-monthly-credit">
    <label for="ollama-monthly-credit" class="input-label">{{
      t('admin.providers.ollamaCloud.monthlyCredit')
    }}</label>
    <input
      id="ollama-monthly-credit"
      v-model="amount"
      type="text"
      inputmode="decimal"
      class="input"
      placeholder="60"
      data-testid="ollama-monthly-credit"
    />
    <p class="input-hint">{{ t('admin.providers.ollamaCloud.monthlyCreditHint') }}</p>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'

// OllamaCreditField.vue edits the optional monthly amount of an Ollama Cloud credit account.
// The create and edit dialogs own the draft text and validate it on submission.

// amount is the caller's draft text in US dollars; blank means that no total is known.
const amount = defineModel<string>({ required: true })
// t resolves the field label and hint from the active locale.
const { t } = useI18n()
</script>
