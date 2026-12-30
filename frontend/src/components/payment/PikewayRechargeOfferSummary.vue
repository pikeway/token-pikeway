<template>
  <dl v-if="percent > 0" class="flex justify-between gap-4 pt-2">
    <dt class="text-gray-500 dark:text-dark-400">{{
      t(mode === 'discount' ? 'payment.rechargeDiscount' : 'payment.rechargeBonus')
    }}</dt>
    <dd class="tabular-nums">{{
      mode === 'discount' ? `${percent}%` : formatBalanceAmount(bonus, { fractionDigits: 2 })
    }}</dd>
  </dl>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useBalanceDisplay } from '@/composables/useBalanceDisplay'

// PikewayRechargeOfferSummary.vue labels the promotion included in a recharge quote.
defineProps<{
  percent: number // Applied tier percentage.
  bonus: number // Included free account units.
  mode?: string // Bonus or discount.
}>()
const { t } = useI18n()
const { formatBalanceAmount } = useBalanceDisplay()
</script>
