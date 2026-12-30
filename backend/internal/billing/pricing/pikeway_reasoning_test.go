package pricing

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_reasoning_test.go checks effort fallback, explicit neutral overrides and copied metadata.

func TestReasoningEffortBillingMultiplier(t *testing.T) {
	price := &ModelPricing{MaxReasoningEffortMultiplier: new(3.0), ReasoningEffortMultipliers: map[string]float64{
		"none": 0.5, "minimal": 0.75, "low": 1, "medium": 1.25, "high": 2, "xhigh": 2.5,
	}}
	for effort, want := range map[string]float64{"none": 0.5, "minimal": 0.75, "low": 1, "medium": 1.25, "high": 2, "xhigh": 2.5, " MAX ": 3, "": 1, "continuous": 1, "unknown": 1} {
		require.Equal(t, want, ReasoningEffortBillingMultiplier(effort, price), effort)
	}
	price.ReasoningEffortMultipliers["max"] = 1
	require.Equal(t, 1.0, ReasoningEffortBillingMultiplier("max", price))
	for _, invalid := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		price.ReasoningEffortMultipliers["high"] = invalid
		require.Equal(t, 1.0, ReasoningEffortBillingMultiplier("high", price))
	}
}

func TestApplyConfigReasoningEffortMultipliers(t *testing.T) {
	base := &ModelPricing{MaxReasoningEffortMultiplier: new(3.0), ReasoningEffortMultipliers: map[string]float64{"low": 0.5, "max": 4}}
	card := ModelPricingEntry{ReasoningEffortMultipliers: map[string]float64{"high": 2, "max": 1}}
	price := ApplyConfigPrice(base, &card)
	require.Equal(t, map[string]float64{"low": 0.5, "high": 2, "max": 1}, price.ReasoningEffortMultipliers)
	price.ReasoningEffortMultipliers["low"] = 9
	require.Equal(t, 0.5, base.ReasoningEffortMultipliers["low"])
	clone := card.Clone()
	clone.ReasoningEffortMultipliers["high"] = 7
	require.Equal(t, 2.0, card.ReasoningEffortMultipliers["high"])
	ApplyConfigReasoningEffortMultipliers(price, &ModelPricingEntry{MaxReasoningEffortMultiplier: new(2.0)})
	require.Equal(t, 2.0, ReasoningEffortBillingMultiplier("max", price))
	quote := EffectiveReasoningEffortMultipliers(price)
	quote["high"] = 99
	require.Equal(t, 2.0, price.ReasoningEffortMultipliers["high"])
}

// TestReasoningEffortResolvedQuotes verifies flat and interval paths share all modifiers.
func TestReasoningEffortResolvedQuotes(t *testing.T) {
	card := &ModelPricingEntry{Models: []string{"model"}, ReasoningEffortMultipliers: map[string]float64{"high": 2, "max": 1}, FastMultiplier: new(2.0), TimePricing: &TimePricingConfig{Timezone: "UTC", Periods: []TimePricingPeriod{{StartTime: "09:00", EndTime: "18:00", Multiplier: 1.5}}}}
	base := &ModelPricing{InputPricePerToken: 0.01, OutputPricePerToken: 0.02, CacheCreationPricePerToken: 0.03, CacheReadPricePerToken: 0.001, MaxReasoningEffortMultiplier: new(3.0)}
	for _, intervals := range [][]PricingInterval{nil, {{MinTokens: 0, InputPrice: new(0.01), OutputPrice: new(0.02), CacheWritePrice: new(0.03), CacheReadPrice: new(0.001)}}} {
		card.Intervals = intervals
		resolved := ResolvePriceCards(card, base, PricingSourceCatalog, true)
		for effort, factor := range map[string]float64{"high": 2, "max": 1, "none": 1, "continuous": 1} {
			input := CostInput{Model: "model", Tokens: UsageTokens{InputTokens: 100, OutputTokens: 20, CacheCreationTokens: 10, CacheReadTokens: 50}, RateMultiplier: 2, ServiceTier: "priority", ReasoningEffort: effort, PricingAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), TimePricingLocation: time.UTC}
			cost, err := CalculateCost(resolved, input)
			require.NoError(t, err)
			require.InDelta(t, 1.75*2*1.5*factor, cost.TotalCost, 1e-12)
			require.InDelta(t, cost.TotalCost*2, cost.ActualCost, 1e-12)
		}
		quote, ok := DisplayPricingFromResolvedAt("model", 2, resolved, time.Time{})
		require.True(t, ok)
		require.Equal(t, map[string]float64{"high": 2, "max": 1}, quote.ReasoningEffortMultipliers)
		require.Nil(t, quote.MaxReasoningEffortMultiplier)
	}
}
