// openaiPlanType.ts names ChatGPT subscription plans. Other platforms use words such as "pro"
// for their own products, so these labels apply to OpenAI providers only.

// OPENAI_PLAN_LABELS maps normalized plan identifiers, as Codex reports them, to the plan
// names shown by Codex.
const OPENAI_PLAN_LABELS: Record<string, string> = {
  free: 'Free',
  go: 'Go',
  plus: 'Plus',
  prolite: 'Pro 100',
  pro: 'Pro 200',
  chatgptpro: 'Pro 200',
  promax: 'Pro 500',
  team: 'Business',
  selfservebusinessusagebased: 'Business',
  selfservebusinessprolite: 'Business Premium',
  business: 'Enterprise',
  enterprise: 'Enterprise',
  ent26: 'Enterprise',
  enterprisecbpusagebased: 'Enterprise',
  enterprisecbpautomation: 'Enterprise (Automation)',
  edu: 'Edu',
  eduplus: 'Edu Plus',
  edupro: 'Edu Pro',
}

// OPENAI_PLAN_PRESETS lists the plans offered for manual selection, using the identifiers
// that OpenAI returns.
export const OPENAI_PLAN_PRESETS = [
  'free',
  'go',
  'plus',
  'prolite',
  'pro',
  'promax',
  'team',
  'self_serve_business_prolite',
  'enterprise',
  'edu',
]

// normalizePlanType removes case and separators, which vary between plan sources.
export function normalizePlanType(value?: string | null): string {
  return (value || '')
    .trim()
    .toLowerCase()
    .replace(/[\s_-]+/g, '')
}

// openAIPlanTypeLabel returns the plan name, or an empty string for unknown plans.
export function openAIPlanTypeLabel(value?: string | null): string {
  return OPENAI_PLAN_LABELS[normalizePlanType(value)] ?? ''
}
