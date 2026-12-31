package completion

import (
	"context"
	"errors"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
)

// context_cache.go prices explicit Gemini caches. Storage is priced by the
// upstream model, because an alias or a price card says nothing about it.

// cacheStorageCost returns the storage bought by result before any multiplier.
func cacheStorageCost(result *Result) float64 {
	if result == nil || result.CacheStorageTokenHours <= 0 {
		return 0
	}
	model := result.UpstreamModel
	if model == "" {
		model = result.Model
	}
	cost := result.CacheStorageTokenHours * pricing.GeminiCacheStoragePrice(model)
	if result.UpstreamPriceFactor > 0 {
		cost *= result.UpstreamPriceFactor
	}
	return cost
}

// QuoteContextCache returns the base charge of a cache operation, including the
// current peak factor but no group or subscription rate. Recording the same
// input charges the same amount.
func (s *Recorder) QuoteContextCache(ctx context.Context, input *Input) (float64, error) {
	if s == nil || input == nil || input.Result == nil || input.APIKey == nil {
		return 0, errors.New("context cache quote requires a result and an api key")
	}
	key, result := s.keyWithBillingSettings(ctx, input.APIKey), SnapshotResult(input.Result)
	at := input.PricingAt
	if at.IsZero() {
		at = s.now()
	}
	multiplier, _ := ComputePeakAwareMultipliers(key, 1, at)
	models := s.models.Candidates(OpenAIUsageBillingModel(result, input.PricingUsageFields), result.BillingModel, input.GroupMappedModel, input.OriginalModel, result.UpstreamModel, result.Model)
	cost, err := s.CalculateOpenAIRecordUsageCostAt(ctx, result, key, models, multiplier, 1, 1, 1, pikewayInclusiveUsageTokens(result), "", at)
	if err != nil {
		return 0, err
	}
	return cost.ActualCost, nil
}
