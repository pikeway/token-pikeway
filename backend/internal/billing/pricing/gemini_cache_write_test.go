package pricing

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
)

func geminiCard(t *testing.T, model string, card *ModelPricingEntry) *ModelPricing {
	t.Helper()
	price, err := ResolveModelPricing(model, &CatalogModelPricing{
		Source: "test", InputCostPerToken: 3e-6, OutputCostPerToken: 15e-6, CacheReadInputTokenCost: 0.15e-6,
		// A published write price never replaces the rate of an estimate.
		CacheCreationInputTokenCost: 9e-6, CacheCreationPricePresent: true,
		InputCostPerTokenPriority: 5.4e-6, PriorityInputPresent: true,
	})
	require.NoError(t, err)
	return ApplyConfigPrice(price, card)
}

func estimatedWrite(written, cached int) UsageTokens {
	return UsageTokens{CacheCreationTokens: written, CacheCreation5mTokens: written, CacheReadTokens: cached, CacheWriteEstimated: true}
}

func TestEstimatedGeminiCacheWriteTokens(t *testing.T) {
	before := GeminiCacheWriteStart.Add(-time.Nanosecond)
	gemini := google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon"}
	vertex := func(model string) google.GenerationRequest {
		return google.GenerationRequest{Surface: google.VertexSurface, Model: model}
	}
	for name, tc := range map[string]struct {
		request          google.GenerationRequest
		at               time.Time
		uncached, cached int
		want             int
	}{
		"before the date":         {gemini, before, 10_000, 0, 0},
		"from the date":           {gemini, GeminiCacheWriteStart, 10_000, 0, 10_000},
		"shortest cached prompt":  {gemini, GeminiCacheWriteStart, 4096, 0, 4096},
		"short prompt":            {gemini, GeminiCacheWriteStart, 4095, 0, 0},
		"partial hit":             {gemini, GeminiCacheWriteStart, 96, 4000, 96},
		"full hit":                {gemini, GeminiCacheWriteStart, 0, 9000, 0},
		"unknown upstream":        {google.GenerationRequest{Model: "gemini-4-neon"}, GeminiCacheWriteStart, 10_000, 0, 0},
		"client turned it off":    {google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", CacheWriteOff: true}, GeminiCacheWriteStart, 10_000, 0, 0},
		"older model":             {google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-3.8-flash"}, GeminiCacheWriteStart, 10_000, 0, 0},
		"gemini carbon":           {google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "models/gemini-4-carbon"}, GeminiCacheWriteStart, 10_000, 0, 10_000},
		"vertex neon":             {vertex("gemini-4-neon"), GeminiCacheWriteStart, 10_000, 0, 10_000},
		"vertex helium":           {vertex("gemini-helium"), GeminiCacheWriteStart, 10_000, 0, 10_000},
		"vertex carbon":           {vertex("gemini-4-carbon"), GeminiCacheWriteStart, 10_000, 0, 0},
		"vertex argon":            {vertex("publishers/google/models/gemini-4-argon"), GeminiCacheWriteStart, 10_000, 0, 0},
		"claude on vertex":        {vertex("claude-opus-5-5"), GeminiCacheWriteStart, 10_000, 0, 0},
		"request time over clock": {google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: before}, GeminiCacheWriteStart.Add(time.Hour), 10_000, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, EstimatedGeminiCacheWriteTokens(tc.request, tc.at, tc.uncached, tc.cached))
		})
	}
	require.Equal(t, "2027-01-12T08:00:00Z", GeminiCacheWriteStart.UTC().Format(time.RFC3339))
}

func TestEstimatedCacheWriteCost(t *testing.T) {
	price := func(value float64) *float64 { return &value }
	const written, cached = 10_000, 20_000
	for name, tc := range map[string]struct {
		model, tier string
		card        *ModelPricingEntry
		want        float64 // USD of the written tokens
	}{
		"catalogue":                {"gemini-4-neon", "", nil, written * 3.75e-6},
		"priority tier":            {"gemini-4-neon", "priority", nil, written * 6.75e-6},
		"billed as another model":  {"gemini-3.8-flash", "", nil, written * 3e-6},
		"input price":              {"gemini-4-neon", "", &ModelPricingEntry{InputPrice: price(2e-6)}, written * 2e-6},
		"output price only":        {"gemini-4-neon", "", &ModelPricingEntry{OutputPrice: price(2e-6)}, written * 3.75e-6},
		"cache write price":        {"gemini-4-neon", "", &ModelPricingEntry{CacheWritePrice: price(1e-6)}, written * 1e-6},
		"five minute price":        {"gemini-4-neon", "", &ModelPricingEntry{CacheWrite5mPrice: price(1e-6)}, written * 1e-6},
		"zero write price":         {"gemini-4-neon", "", &ModelPricingEntry{CacheWritePrice: price(0)}, written * 3e-6},
		"zero input price":         {"gemini-4-neon", "", &ModelPricingEntry{InputPrice: price(0), CacheWritePrice: price(0)}, 0},
		"price multiplier applied": {"gemini-4-neon", "", &ModelPricingEntry{PriceMultiplier: price(2)}, written * 7.5e-6},
	} {
		t.Run(name, func(t *testing.T) {
			cost := ComputeTokenBreakdownAt(geminiCard(t, tc.model, tc.card), estimatedWrite(written, cached), 2, tc.tier, true, GeminiCacheWriteStart)
			require.InDelta(t, tc.want, cost.CacheCreationCost, 1e-12)
			require.Zero(t, cost.InputCost)
			require.InDelta(t, cost.TotalCost*2, cost.ActualCost, 1e-12, "the user rate applies once")
			require.Equal(t, written, cost.CacheWrite.BilledTotal)
			require.Equal(t, written, cost.CacheWrite.Billed5m)
			require.True(t, cost.CacheWrite.Estimated)
			require.Nil(t, cost.CacheWrite.Anomaly)
		})
	}

	reported := estimatedWrite(written, cached)
	reported.CacheWriteEstimated = false
	cost := ComputeTokenBreakdownAt(geminiCard(t, "gemini-4-neon", nil), reported, 1, "", true, GeminiCacheWriteStart)
	require.InDelta(t, written*9e-6, cost.CacheCreationCost, 1e-12, "a reported write keeps the published price")
	require.False(t, cost.CacheWrite.Estimated)
}

func TestEstimatedCacheWriteFollowsContextPrices(t *testing.T) {
	two, half := 2.0, 0.5
	base := geminiCard(t, "gemini-4-neon", nil)
	tier := *base
	tier.InputPricePerToken = 6e-6
	base.ContextPrices = []ContextModelPrice{{Threshold: 20_000, Pricing: &tier}}
	cost := ComputeTokenBreakdownAt(base, estimatedWrite(10_000, 20_000), 1, "", true, GeminiCacheWriteStart)
	require.InDelta(t, 10_000*7.5e-6, cost.CacheCreationCost, 1e-12, "long context")

	base = geminiCard(t, "gemini-4-neon", nil)
	base.ImageInputPricePerToken, base.ImageInputPriceExplicit = 1e-6, true
	tokens := estimatedWrite(10_000, 0)
	tokens.ImageInputTokens = 4000
	cost = ComputeTokenBreakdownAt(base, tokens, 1, "", true, GeminiCacheWriteStart)
	require.InDelta(t, 1.25*(6000*3e-6+4000*1e-6), cost.CacheCreationCost, 1e-12, "image input price")
	image := 2e-6
	custom := ApplyConfigPrice(base, &ModelPricingEntry{ImageInputPrice: &image})
	cost = ComputeTokenBreakdownAt(custom, tokens, 1, "", true, GeminiCacheWriteStart)
	require.InDelta(t, 1.25*6000*3e-6+4000*2e-6, cost.CacheCreationCost, 1e-12, "configured image input price")

	for name, tc := range map[string]struct {
		interval PricingInterval
		want     float64
	}{
		"no override":      {PricingInterval{}, 3.75e-6},
		"input multiplier": {PricingInterval{InputMultiplier: &two}, 7.5e-6},
		"write multiplier": {PricingInterval{CacheWriteMultiplier: &half}, 1.875e-6},
		"both multipliers": {PricingInterval{InputMultiplier: &two, CacheWriteMultiplier: &half}, 1.875e-6},
		"input price":      {PricingInterval{InputPrice: &image}, 2e-6},
		"write price":      {PricingInterval{CacheWritePrice: &image}, 2e-6},
	} {
		t.Run(name, func(t *testing.T) {
			price := IntervalToModelPricingWithBase(&tc.interval, false, nil, geminiCard(t, "gemini-4-neon", nil))
			cost := ComputeTokenBreakdownAt(price, estimatedWrite(10_000, 0), 1, "", false, GeminiCacheWriteStart)
			require.InDelta(t, 10_000*tc.want, cost.CacheCreationCost, 1e-12)
		})
	}
}

func TestEstimatedCacheWriteDisplayPrice(t *testing.T) {
	price := geminiCard(t, "gemini-4-neon", nil)
	before := BuildTokenDisplayPricingAt(price, 2, GeminiCacheWriteStart.Add(-time.Second))
	require.InDelta(t, 18e-6, before.CacheWritePricePerToken, 1e-12)
	after := BuildTokenDisplayPricingAt(price, 2, GeminiCacheWriteStart)
	require.InDelta(t, 7.5e-6, after.CacheWritePricePerToken, 1e-12)
	require.InDelta(t, 13.5e-6, after.FastCacheWritePricePerToken, 1e-12)

	input := 2e-6
	custom := BuildTokenDisplayPricingAt(geminiCard(t, "gemini-4-neon", &ModelPricingEntry{InputPrice: &input}), 1, GeminiCacheWriteStart)
	require.InDelta(t, 9e-6, custom.CacheWritePricePerToken, 1e-12)
}
