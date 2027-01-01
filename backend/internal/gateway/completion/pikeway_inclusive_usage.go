package completion

import "github.com/TokenFlux/TokenRouter/internal/billing/pricing"

// pikeway_inclusive_usage.go carries every observed cache lifetime into inclusive-input pricing.

func pikewayInclusiveUsageTokens(result *Result) pricing.UsageTokens {
	u := result.Usage
	tokens := pricing.UsageTokens{
		ImageInputTokens:       u.ImageInputTokens,
		ImageCacheReadTokens:   u.ImageCacheReadTokens,
		OutputTokens:           u.OutputTokens,
		CacheCreationTokens:    u.CacheCreationInputTokens,
		CacheCreation5mTokens:  u.CacheCreation5mTokens,
		CacheCreation1hTokens:  u.CacheCreation1hTokens,
		CacheCreation30mTokens: u.CacheCreation30mTokens,
		CacheCreation12hTokens: u.CacheCreation12hTokens,
		CacheReadTokens:        u.CacheReadInputTokens,
		ImageOutputTokens:      u.ImageOutputTokens,
		CacheWriteEstimated:    u.CacheWriteEstimated,
	}
	tokens.InputTokens = max(u.InputTokens-u.CacheReadInputTokens-pricing.EffectiveCacheWriteTotal(tokens), 0)
	return tokens
}
