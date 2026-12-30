<template>
  <template v-if="quote.percent > 0">
    <span class="text-xs text-danger">{{
      mode === 'discount' ? `${quote.percent}% OFF` : `+${quote.percent}%`
    }}</span>
    <span class="w-full text-xs">{{
      mode === 'discount'
        ? formatPaymentAmount(quote.payBase, currency)
        : formatBalanceAmount(quote.credited, { fractionDigits: 2 })
    }}</span>
  </template>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import type { RechargeBonusTier } from '@/api/payment.types'
import { useBalanceDisplay } from '@/composables/useBalanceDisplay'
import { formatPaymentAmount } from '@/utils/payment/currency'
import { quoteRechargeOffer } from '@/utils/payment/pikewayRechargeOffer'

// PikewayRechargePreset.vue displays campaign price tags inside existing amount presets.
const props = defineProps<{
  amount: number // Original pricing principal.
  currency: string // Pricing currency.
  multiplier: number // Effective buyer rate.
  tiers?: RechargeBonusTier[] // Configured thresholds.
  mode?: string // Bonus or discount.
}>()
const { formatBalanceAmount } = useBalanceDisplay()
const quote = computed(() =>
  quoteRechargeOffer(props.amount, props.multiplier, props.tiers, props.mode, props.currency),
)
</script>
