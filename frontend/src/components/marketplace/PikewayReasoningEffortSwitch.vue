<template>
  <div
    v-if="options.length"
    v-segmented
    class="segmented max-w-full flex-wrap"
    data-testid="pricing-effort-switch"
  >
    <button
      type="button"
      class="segmented-item px-2 py-0.5 text-xs font-semibold"
      :class="{ 'segmented-item-active': selected === '' }"
      @click="select('')"
    >
      {{ t('marketplace.pricingDefaultEffort') }}
    </button>
    <button
      v-for="option in options"
      :key="option.effort"
      type="button"
      class="segmented-item px-2 py-0.5 text-xs font-semibold"
      :class="{ 'segmented-item-active': selected === option.effort }"
      @click="select(option.effort)"
    >
      {{ option.effort === 'max' ? t('marketplace.pricingMaxEffort') : option.effort }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { vSegmented } from '@/directives/segmented'
import type { MarketplaceModelPricing } from '@/api/marketplace.types'
import { reasoningPricingOptions } from './pikewayReasoningPricing'

// PikewayReasoningEffortSwitch.vue selects and emits one effective final-effort quote factor.
const props = defineProps<{
  pricing: MarketplaceModelPricing // Effective public price metadata.
}>()
const emit = defineEmits<{
  update: [factor: number] // Selected token quote factor.
}>()
const { t } = useI18n()
const selected = ref('')
const options = computed(() => reasoningPricingOptions(props.pricing))
const factor = computed(
  () => options.value.find((option) => option.effort === selected.value)?.multiplier ?? 1,
)
watch(factor, (value) => emit('update', value), { immediate: true })

// select retains the user's choice while the disclosure remains mounted.
function select(effort: string) {
  selected.value = effort
}
</script>
