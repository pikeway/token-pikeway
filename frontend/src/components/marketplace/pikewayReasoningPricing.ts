import type { MarketplaceModelPricing } from '@/api/marketplace.types'

// pikewayReasoningPricing.ts projects effective token-effort factors for public quotes.
// A generic maximum overrides the compatibility scalar, including a neutral one.
export function reasoningPricingOptions(pricing: MarketplaceModelPricing) {
  if (pricing.pricing_mode !== 'token') return []
  const factors = { ...pricing.reasoning_effort_multipliers }
  if (factors.max == null && pricing.max_reasoning_effort_multiplier != null) {
    factors.max = pricing.max_reasoning_effort_multiplier
  }
  return ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']
    .filter((effort) => Number.isFinite(factors[effort]) && factors[effort]! > 0)
    .map((effort) => ({ effort, multiplier: factors[effort]! }))
}
