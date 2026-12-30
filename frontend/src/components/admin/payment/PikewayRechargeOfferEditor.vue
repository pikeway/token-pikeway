<template>
  <div class="space-y-4">
    <Select
      :model-value="mode"
      :options="modeOptions"
      :aria-label="t('admin.settings.payment.offerMode')"
      @update:model-value="emit('update:mode', String($event))"
    />
    <p class="input-hint">{{ t('admin.settings.payment.offerHint', { currency }) }}</p>
    <div v-for="(tier, index) in modelValue" :key="index" class="grid grid-cols-3 gap-2">
      <label class="input-label"
        >{{ t('admin.settings.payment.offerThreshold', { currency }) }}
        <input
          type="number"
          min="0"
          step="0.01"
          class="input"
          :value="tier.min_amount"
          @input="updateTier(index, 'min_amount', $event)"
        />
      </label>
      <label class="input-label"
        >{{ t('admin.settings.payment.offerPercent') }}
        <input
          type="number"
          min="0"
          :max="mode === 'discount' ? 99.99 : 1000"
          step="0.01"
          class="input"
          :value="tier.bonus_percent"
          @input="updateTier(index, 'bonus_percent', $event)"
        />
      </label>
      <button
        type="button"
        class="btn btn-secondary self-end"
        @click="
          emit(
            'update:modelValue',
            modelValue.filter((_, i) => i !== index),
          )
        "
        >{{ t('common.delete') }}</button
      >
    </div>
    <p v-if="!validRechargeOfferTiers(modelValue, mode)" role="alert" class="text-sm text-danger">{{
      t('admin.settings.payment.offerInvalid')
    }}</p>
    <button
      type="button"
      class="btn btn-secondary"
      :disabled="modelValue.length >= 20"
      @click="addTier"
      >{{ t('admin.settings.payment.offerAdd') }}</button
    >
    <p v-for="(tier, index) in sortedTiers" :key="tier.min_amount" class="input-hint"
      >{{ tier.min_amount }} ≤ {{ currency }}
      {{ index + 1 < sortedTiers.length ? `< ${sortedTiers[index + 1].min_amount}` : '' }}:
      {{ mode === 'discount' ? `${tier.bonus_percent}% OFF` : `+${tier.bonus_percent}%` }}</p
    >
    <label class="input-label"
      >{{ t('admin.settings.payment.offerNotice') }}
      <textarea
        class="input"
        rows="4"
        maxlength="10000"
        :value="notice"
        @input="emit('update:notice', ($event.target as HTMLTextAreaElement).value)"
      />
    </label>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import type { RechargeBonusTier } from '@/api/payment.types'
import { validRechargeOfferTiers } from '@/utils/payment/pikewayRechargeOffer'

// PikewayRechargeOfferEditor.vue edits campaign thresholds, mode and Markdown notice in the shared settings draft.
const props = defineProps<{
  modelValue: RechargeBonusTier[] // Draft thresholds, including invalid edits for correction.
  mode: string // Campaign mode.
  notice: string // Campaign Markdown.
  currency: string // Pricing base currency.
}>()
const emit = defineEmits<{
  'update:modelValue': [value: RechargeBonusTier[]] // Updated tier draft.
  'update:mode': [value: string] // Selected campaign mode.
  'update:notice': [value: string] // Campaign Markdown draft.
}>()
const { t } = useI18n()
const modeOptions = computed(() => [
  { value: 'bonus', label: t('admin.settings.payment.offerBonus') },
  { value: 'discount', label: t('admin.settings.payment.offerDiscount') },
])
const sortedTiers = computed(() =>
  [...props.modelValue].sort((a, b) => a.min_amount - b.min_amount),
)

/** updateTier preserves invalid values for explicit validation instead of silently rounding. */
function updateTier(index: number, field: keyof RechargeBonusTier, event: Event) {
  const text = (event.target as HTMLInputElement).value
  emit(
    'update:modelValue',
    props.modelValue.map((tier, i) =>
      i === index ? { ...tier, [field]: text === '' ? Number.NaN : Number(text) } : tier,
    ),
  )
}

/** addTier appends an editable threshold above the current draft. */
function addTier() {
  const highest = Math.max(
    0,
    ...props.modelValue.map((tier) => (Number.isFinite(tier.min_amount) ? tier.min_amount : 0)),
  )
  emit('update:modelValue', [...props.modelValue, { min_amount: highest + 100, bonus_percent: 10 }])
}
</script>
