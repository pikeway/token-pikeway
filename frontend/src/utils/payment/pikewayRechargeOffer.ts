import type { RechargeBonusTier } from '@/api/payment.types'
import { paymentCurrencyFractionDigits } from './currency'
import { calculateRechargeCredit } from './rechargeCredit'

// pikewayRechargeOffer.ts composes tier campaigns with the effective account recharge rate.
// Integer decimal multiplication matches the server before FX and fee calculation.

/** quoteRechargeOffer returns the payment principal and delivered units for a campaign. */
export function quoteRechargeOffer(
  principal: number,
  multiplier: number,
  tiers: RechargeBonusTier[] = [],
  mode = 'bonus',
  currency = 'CNY',
) {
  const base = calculateRechargeCredit(principal, multiplier)
  const quote = { payBase: principal, credited: base, bonus: 0, percent: 0 }
  if (
    !Number.isFinite(principal) ||
    principal <= 0 ||
    !Number.isFinite(base) ||
    base <= 0 ||
    base >= 1e12
  )
    return quote
  const tier = tiers
    .filter((entry) => entry.min_amount <= principal && entry.min_amount >= 0)
    .sort((a, b) => b.min_amount - a.min_amount)[0]
  const percent = tier?.bonus_percent ?? 0
  if (!Number.isFinite(percent) || percent <= 0 || percent > 1000) return quote
  if (mode === 'discount') {
    if (percent >= 100) return quote
    // Percentages have two fractional digits. Subtract integer basis points to
    // avoid binary subtraction before the exact decimal multiplication.
    const factor = (10000 - Math.round(percent * 100)) / 10000
    quote.payBase = multiplyRechargeDecimal(
      principal,
      factor,
      paymentCurrencyFractionDigits(currency),
    )
    if (quote.payBase >= principal) return quote
    quote.bonus = Math.max(
      0,
      Math.round((base - calculateRechargeCredit(quote.payBase, multiplier)) * 100) / 100,
    )
  } else {
    const basisPoints = Math.round(percent * 100)
    quote.bonus = multiplyRechargeDecimal(base, basisPoints / 10000, 2)
    quote.credited = (Math.round(base * 100) + Math.round(quote.bonus * 100)) / 100
  }
  quote.percent = percent
  return quote
}

/** validRechargeOfferTiers validates a draft before sending it to the server. */
export function validRechargeOfferTiers(tiers: RechargeBonusTier[], mode: string): boolean {
  if (tiers.length > 20) return false
  const seen = new Set<number>()
  return tiers.every((tier) => {
    const valid =
      Number.isFinite(tier.min_amount) &&
      tier.min_amount >= 0 &&
      tier.min_amount < 1e12 &&
      Number.isFinite(tier.bonus_percent) &&
      tier.bonus_percent >= 0 &&
      tier.bonus_percent <= 1000 &&
      (mode !== 'discount' || tier.bonus_percent < 100) &&
      Number(tier.min_amount.toFixed(2)) === tier.min_amount &&
      Number(tier.bonus_percent.toFixed(2)) === tier.bonus_percent &&
      !seen.has(tier.min_amount)
    seen.add(tier.min_amount)
    return valid
  })
}

/** multiplyRechargeDecimal rounds an exact positive decimal product to the requested scale. */
function multiplyRechargeDecimal(principal: number, multiplier: number, digits: number): number {
  const [a, ae] = offerDecimalParts(principal)
  const [b, be] = offerDecimalParts(multiplier)
  const coefficient = a * b
  const exponent = ae + be + digits
  const scale = 10n ** BigInt(Math.abs(exponent))
  const units = exponent >= 0 ? coefficient * scale : (coefficient + scale / 2n) / scale
  return Number(units) / 10 ** digits
}

/** offerDecimalParts retains the number's shortest decimal representation. */
function offerDecimalParts(value: number): [bigint, number] {
  const [mantissa, exponent = '0'] = value.toString().split('e')
  const [whole, fraction = ''] = mantissa.split('.')
  return [BigInt(whole + fraction), Number(exponent) - fraction.length]
}
