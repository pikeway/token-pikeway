import { normalizePlanType, OPENAI_PLAN_PRESETS, openAIPlanTypeLabel } from '@/utils/openaiPlanType'

// planType.ts reads, displays, and updates provider subscription-plan
// overrides for the editor. Stored values and visible labels can differ:
// chatgptpro and pro both display as Pro 200, while a saved custom string still
// needs a selectable entry. Credential reads accept strings so invalid data
// cannot become a custom option.
//
// Option construction keeps the current stored value when it spells a preset
// differently, then appends a value that matches no preset.
// Applying a blank selection deletes the credential field, allowing later
// provider processing to determine its plan. Display formatting never
// rewrites an unknown input.

// PlanTypeOption represents a stored plan value and its displayed selector
// label.
export interface PlanTypeOption {
  value: string // Stored plan value.
  label: string // Visible selector label.
  [key: string]: unknown // Additional Select metadata.
}

// planTypeDisplayLabel returns the ChatGPT plan name for a recognized value and unknown
// inputs exactly as supplied.
export function planTypeDisplayLabel(value: string): string {
  return openAIPlanTypeLabel(value) || value
}

// readPlanType returns a trimmed plan string from provider credentials, or
// an empty string. Missing credentials and non-string values remain empty so
// forms do not retain invalid custom options.
export function readPlanType(credentials: Record<string, unknown> | undefined | null): string {
  const v = credentials?.plan_type
  return typeof v === 'string' ? v.trim() : ''
}

// buildPlanTypeOptions supplies the clear option and subscription presets
// while keeping a saved provider value selectable. A saved spelling of a preset,
// such as chatgptpro for Pro 200, takes the place of that preset with its exact
// stored value, and other values are appended.
//
// Keeping the saved value separate from its display label prevents opening
// and saving the editor from replacing a canonical subscription value merely
// because the selector presents a shorter label.
export function buildPlanTypeOptions(current: string, clearLabel: string): PlanTypeOption[] {
  const cur = (current || '').trim()
  const planKey = (value: string) => normalizePlanType(value).replace(/^chatgpt/, '')
  const values = OPENAI_PLAN_PRESETS.map((preset) =>
    cur && planKey(preset) === planKey(cur) ? cur : preset,
  )
  if (cur && !values.includes(cur)) values.push(cur)
  return [
    { value: '', label: clearLabel },
    ...values.map((value) => ({ value, label: planTypeDisplayLabel(value) })),
  ]
}

// applyPlanType writes a trimmed plan value into the supplied credential
// object and returns that same object. Empty values delete the field so
// subsequent provider processing can determine the plan.
export function applyPlanType(
  credentials: Record<string, unknown>,
  planType: string,
): Record<string, unknown> {
  const pt = (planType || '').trim()
  if (pt) {
    credentials.plan_type = pt
  } else {
    delete credentials.plan_type
  }
  return credentials
}
