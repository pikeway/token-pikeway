<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { PikewayModerationEngine } from '@/api/admin/pikewayModeration'

/** PikewayEngineSelect.vue selects the audit profile and explains text-only coverage. */
defineProps<{ modelValue: PikewayModerationEngine; disabled?: boolean }>()
defineEmits<{ 'update:modelValue': [value: PikewayModerationEngine] }>()
const { t } = useI18n()
</script>

<template>
  <div class="space-y-2">
    <label class="input-label" for="pikeway-moderation-engine">{{
      t('admin.riskControl.pikewayEngine')
    }}</label>
    <select
      id="pikeway-moderation-engine"
      class="input"
      :value="modelValue"
      :disabled="disabled"
      @change="
        $emit(
          'update:modelValue',
          ($event.target as HTMLSelectElement).value as PikewayModerationEngine,
        )
      "
    >
      <option value="openai">OpenAI Moderation</option>
      <option value="typesafe">TypeSafe SystemOne</option>
    </select>
    <p
      v-if="modelValue === 'typesafe'"
      class="text-sm text-amber-700 dark:text-amber-300"
      role="note"
    >
      {{ t('admin.riskControl.pikewayTypeSafeCoverage') }}
    </p>
  </div>
</template>
