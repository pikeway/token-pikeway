// pikewayCodexAutoReset.ts is a Pikeway addition: the automatic use of a ChatGPT account's limit
// resets. The keys in the provider's extra are the same as in Sub2API, except the one with the
// prefix pikeway; thresholds are 0-1 there.

export interface CodexAutoReset {
  enabled: boolean
  use5h: boolean
  use7d: boolean
  beforeExpiry: boolean
  percent5h: number
  percent7d: number
}

type Extra = Record<string, unknown>

const percent = (value: unknown) => {
  const share = Number(value)
  return share > 0 && share <= 1 ? Number((share * 100).toFixed(1)) : 100
}

export function readCodexAutoReset(extra?: unknown): CodexAutoReset {
  const from = (extra ?? {}) as Extra
  const enabled = from.auto_reset_credit_enabled === true
  return {
    enabled,
    // A new rule starts with the weekly limit only: the 5 hour limit ends by itself soon.
    use5h: enabled && from.auto_reset_credit_5h_disabled !== true,
    use7d: from.auto_reset_credit_7d_disabled !== true,
    beforeExpiry: from.pikeway_auto_reset_credit_before_expiry === true,
    percent5h: percent(from.auto_reset_credit_5h_threshold),
    percent7d: percent(from.auto_reset_credit_7d_threshold),
  }
}

export function isCodexAutoResetValid(rule: CodexAutoReset): boolean {
  const ok = (value: number) => Number(value) >= 1 && Number(value) <= 100
  return (
    !rule.enabled ||
    ((rule.use5h || rule.use7d || rule.beforeExpiry) &&
      (!rule.use5h || ok(rule.percent5h)) &&
      (!rule.use7d || ok(rule.percent7d)))
  )
}

// applyCodexAutoReset puts a changed rule into an update payload, whose extra replaces the stored one.
export function applyCodexAutoReset(
  payload: { extra?: Record<string, unknown> },
  provider: { platform: string; type: string; extra?: unknown },
  rule: CodexAutoReset,
): void {
  if (provider.platform !== 'openai' || provider.type !== 'oauth') return
  if (JSON.stringify(rule) === JSON.stringify(readCodexAutoReset(provider.extra))) return
  payload.extra = {
    ...((payload.extra ?? provider.extra ?? {}) as Extra),
    auto_reset_credit_enabled: rule.enabled,
    auto_reset_credit_5h_disabled: !rule.use5h,
    auto_reset_credit_7d_disabled: !rule.use7d,
    pikeway_auto_reset_credit_before_expiry: rule.beforeExpiry,
    auto_reset_credit_5h_threshold: Number(rule.percent5h) / 100,
    auto_reset_credit_7d_threshold: Number(rule.percent7d) / 100,
  }
}
