import { expect, it } from 'vitest'
import { pricingEntryFromAPI, pricingEntryToAPI, validatePricingForm } from '../pricingForm'
import type { ModelPricingEntry } from '@/api/admin/pricing'
const fullPricing = (): ModelPricingEntry => ({
  models: ['model'],
  billing_mode: 'token',
  input_price: 1e-6,
  output_price: null,
  cache_write_price: null,
  cache_read_price: null,
  image_input_price: null,
  image_output_price: null,
  per_request_price: null,
  intervals: [],
})
const t = (key: string) => key

// pikewayReasoning.spec.ts verifies final-effort draft conversion and validation.

// Effort maps retain neutral overrides and copied drafts while rejecting invalid fixed efforts.
it('round-trips reasoning overrides with legacy max compatibility', () => {
  const api = { ...fullPricing(), reasoning_effort_multipliers: { none: 0.5, high: 2, max: 1 } }
  const form = pricingEntryFromAPI(api)
  expect(pricingEntryToAPI(form)).toMatchObject(api)
  form.reasoning_effort_multipliers!.high = '3'
  expect(api.reasoning_effort_multipliers.high).toBe(2)
  expect(pricingEntryToAPI(form).reasoning_effort_multipliers!.high).toBe(3)
  form.reasoning_effort_multipliers!.high = ''
  expect(pricingEntryToAPI(form).reasoning_effort_multipliers).toEqual({ none: 0.5, max: 1 })
  for (const invalid of [0, -1, Infinity, NaN]) {
    form.reasoning_effort_multipliers!.high = invalid
    expect(validatePricingForm([form], t)).toContain('tierMultiplierMustBePositive')
  }
  form.reasoning_effort_multipliers = { continuous: 2 }
  expect(validatePricingForm([form], t)).toContain('invalidReasoningEffort')
})
