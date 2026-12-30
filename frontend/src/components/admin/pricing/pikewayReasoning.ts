import type { PricingFormEntry } from './types'

// pikewayReasoning.ts converts and validates copied fixed-effort multiplier drafts.
// A missing entry inherits existing prices, while an explicit one overrides only
// its final fixed effort. Max retains the legacy field until the administrator edits it.

export const reasoningEfforts = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']

type ReasoningDraft = Record<string, number | string | null>

export function reasoningDraftFromAPI(
  factors?: Record<string, number>,
): ReasoningDraft | undefined {
  return factors ? { ...factors } : undefined
}

export function reasoningDraftToAPI(factors?: ReasoningDraft): Record<string, number> | undefined {
  return factors
    ? Object.fromEntries(
        Object.entries(factors)
          .filter(([, value]) => value != null && value !== '')
          .map(([effort, value]) => [effort, Number(value)]),
      )
    : undefined
}

export function validateReasoningDraft(
  entry: PricingFormEntry,
  t: (key: string, params?: Record<string, unknown>) => string,
): string | null {
  const factors = entry.reasoning_effort_multipliers ?? {}
  if (Object.keys(factors).some((effort) => !reasoningEfforts.includes(effort))) {
    return t('admin.pricing.form.invalidReasoningEffort')
  }
  const configured = Object.values(factors).filter((value) => value != null && value !== '')
  if (configured.some((value) => !Number.isFinite(Number(value)) || Number(value) <= 0)) {
    return t('admin.pricing.form.tierMultiplierMustBePositive', { models: entry.models.join(', ') })
  }
  return entry.billing_mode !== 'token' && configured.length > 0
    ? t('admin.pricing.form.reasoningTokenOnly')
    : null
}

export function configuredReasoningMultipliers(entry: PricingFormEntry): ReasoningDraft {
  const factors = { ...entry.reasoning_effort_multipliers }
  if (factors.max == null && entry.max_reasoning_effort_multiplier != null) {
    factors.max = entry.max_reasoning_effort_multiplier
  }
  return Object.fromEntries(
    Object.entries(factors).filter(([, value]) => value != null && value !== ''),
  )
}
