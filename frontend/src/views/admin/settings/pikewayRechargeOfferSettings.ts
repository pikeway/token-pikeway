import type { RechargeBonusTier } from '@/api/payment.types'
import { validRechargeOfferTiers } from '@/utils/payment/pikewayRechargeOffer'

// pikewayRechargeOfferSettings.ts validates and serializes the optional campaign draft.
interface RechargeOfferDraft {
  payment_recharge_bonus_tiers?: RechargeBonusTier[] // Saved or edited thresholds.
  payment_recharge_bonus_mode?: string // Bonus or discount.
  payment_recharge_bonus_notice?: string // Campaign Markdown.
}

/** pikewayValidateRechargeOffer rejects invalid rows before the bulk settings request. */
export function pikewayValidateRechargeOffer(
  form: RechargeOfferDraft,
  translate: (key: string) => string,
  showError: (message: string) => unknown,
): boolean {
  if (
    validRechargeOfferTiers(
      form.payment_recharge_bonus_tiers ?? [],
      form.payment_recharge_bonus_mode ?? 'bonus',
    )
  )
    return true
  showError(translate('admin.settings.payment.offerInvalid'))
  return false
}

/** pikewayRechargeOfferPayload preserves explicit empty tiers as a clearing operation. */
export function pikewayRechargeOfferPayload(form: RechargeOfferDraft) {
  return {
    payment_recharge_bonus_tiers: form.payment_recharge_bonus_tiers ?? [],
    payment_recharge_bonus_mode: form.payment_recharge_bonus_mode ?? 'bonus',
    payment_recharge_bonus_notice: form.payment_recharge_bonus_notice ?? '',
  }
}
