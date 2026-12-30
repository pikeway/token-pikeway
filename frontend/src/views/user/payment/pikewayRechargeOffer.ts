import { computed, type Ref } from 'vue'
import DOMPurify from 'dompurify'
import { marked } from 'marked'
import type { CheckoutInfoResponse } from '@/api/payment.types'
import { quoteRechargeOffer } from '@/utils/payment/pikewayRechargeOffer'

// pikewayRechargeOffer.ts binds campaign previews and safe campaign copy to checkout observations.

/** usePikewayRechargeOffer derives offer terms without changing personal-rate selection. */
export function usePikewayRechargeOffer(
  checkout: Ref<CheckoutInfoResponse>,
  principal: Ref<number>,
  multiplier: Ref<number>,
  currency: Ref<string>,
) {
  const rechargeOffer = computed(() =>
    quoteRechargeOffer(
      principal.value,
      multiplier.value,
      checkout.value.recharge_bonus_tiers,
      checkout.value.recharge_bonus_mode,
      currency.value,
    ),
  )
  const renderedOfferNotice = computed(() =>
    DOMPurify.sanitize(marked.parse(checkout.value.recharge_bonus_notice || '') as string),
  )
  const hasRechargeOffer = computed(() => Boolean(checkout.value.recharge_bonus_tiers?.length))
  const hasRechargeDiscount = computed(
    () => checkout.value.recharge_bonus_mode === 'discount' && hasRechargeOffer.value,
  )
  return { rechargeOffer, renderedOfferNotice, hasRechargeOffer, hasRechargeDiscount }
}
