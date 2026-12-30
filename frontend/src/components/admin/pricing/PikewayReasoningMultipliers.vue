<template>
  <div class="mt-3 grid max-w-2xl grid-cols-2 gap-2 sm:grid-cols-3">
    <div v-for="effort in reasoningEfforts" :key="effort">
      <label class="text-xs text-gray-400">{{
        t('admin.pricing.form.reasoningEffortMultiplier', { effort })
      }}</label>
      <input
        :value="
          effort === 'max'
            ? (entry.reasoning_effort_multipliers?.max ?? entry.max_reasoning_effort_multiplier)
            : entry.reasoning_effort_multipliers?.[effort]
        "
        @input="updateFactor(effort, ($event.target as HTMLInputElement).value)"
        type="number"
        step="any"
        min="0.000001"
        class="input mt-0.5 text-sm"
        :data-testid="
          effort === 'max' ? 'max-reasoning-effort-multiplier' : `reasoning-multiplier-${effort}`
        "
        :placeholder="
          effort === 'max' ? maxPlaceholder : t('admin.pricing.form.multiplierPlaceholder')
        "
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { reasoningEfforts } from './pikewayReasoning'
import type { PricingFormEntry } from './types'

// PikewayReasoningMultipliers.vue edits fixed-effort overrides without mutating parent drafts.
const props = defineProps<{
  entry: PricingFormEntry // Parent-owned shared price draft.
  maxPlaceholder: string // Catalog-aware maximum-effort inheritance hint.
}>()
const emit = defineEmits<{
  update: [entry: PricingFormEntry] // Copied draft with the changed factor.
}>()
const { t } = useI18n()

// updateFactor retires the legacy maximum field only when that effort is edited.
function updateFactor(effort: string, value: string) {
  emit('update', {
    ...props.entry,
    max_reasoning_effort_multiplier:
      effort === 'max' ? null : props.entry.max_reasoning_effort_multiplier,
    reasoning_effort_multipliers: { ...props.entry.reasoning_effort_multipliers, [effort]: value },
  })
}
</script>
