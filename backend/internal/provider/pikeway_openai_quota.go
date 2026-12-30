package provider

// pikeway_openai_quota.go distinguishes explicit quota exhaustion without a
// reset from transient rate limits while preserving existing disposition values.

// OpenAI429UsageLimit requires quota fallback cooling rather than a transient
// same-provider retry window. A reset is optional for this structured evidence.
const OpenAI429UsageLimit OpenAI429Disposition = OpenAI429QuotaReset + 1
