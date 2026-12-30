package pricingcontract

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	billingtestkit "github.com/TokenFlux/TokenRouter/internal/billing/testkit"
)

// pikeway_reasoning_scenario_test.go verifies final-effort overrides through shared resolution and calculation.

// TestReasoningPricing_FinalEffortAndQuote uses one resolver for final-effort settlement and display.
func TestReasoningPricing_FinalEffortAndQuote(t *testing.T) {
	bs := newCalculator(nil)
	resolver := billingtestkit.PriceResolver(nil, bs)
	card := pricing.ModelPricingEntry{
		Models: []string{"claude-fable-5-1"}, ReasoningEffortMultipliers: map[string]float64{"none": 0.5, "high": 2, "max": 1}, FastMultiplier: new(2.0),
		TimePricing: &pricing.TimePricingConfig{Timezone: "UTC", Periods: []pricing.TimePricingPeriod{{StartTime: "09:00", EndTime: "18:00", Multiplier: 1.5}}},
	}
	base, err := bs.GetModelPricing("claude-fable-5-1")
	require.NoError(t, err)
	resolved := &pricing.ResolvedPricing{Mode: pricing.BillingModeToken, BasePricing: base, Source: pricing.PricingSourceCatalog, ConfigPricing: &card}
	pricing.ApplyPricingModifiers(resolved, &card)
	resolved.Intervals = []pricing.PricingInterval{{MinTokens: 0, InputPrice: new(0.01), OutputPrice: new(0.02), CacheWritePrice: new(0.03), CacheReadPrice: new(0.001)}}
	input := billing.CostInput{Ctx: context.Background(), Model: "claude-fable-5-1", RateMultiplier: 2, Tokens: pricing.UsageTokens{InputTokens: 100, OutputTokens: 20, CacheCreationTokens: 10, CacheReadTokens: 50}, Resolver: resolver, Resolved: resolved, ServiceTier: "priority", PricingAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	for effort, factor := range map[string]float64{"": 1, "none": 0.5, "high": 2, "max": 1, "xhigh": 1, "continuous": 1} {
		input.ReasoningEffort = effort
		cost, err := bs.CalculateCostUnified(input)
		require.NoError(t, err)
		require.InDelta(t, 1.75*2*1.5*factor, cost.TotalCost, 1e-12)
		require.InDelta(t, cost.TotalCost*2, cost.ActualCost, 1e-12)
	}
	quote, ok := pricing.DisplayPricingFromResolvedAt(input.Model, 2, resolved, input.PricingAt)
	require.True(t, ok)
	require.Equal(t, map[string]float64{"none": 0.5, "high": 2, "max": 1}, quote.ReasoningEffortMultipliers)
	require.Nil(t, quote.MaxReasoningEffortMultiplier)
	// Omitted max in a partial map continues to inherit the catalog's threefold default.
	delete(card.ReasoningEffortMultipliers, "max")
	inherited := pricing.ApplyConfigPrice(base, &card)
	require.Equal(t, 3.0, pricing.ReasoningEffortBillingMultiplier("max", inherited))
	require.Equal(t, map[string]float64{"none": 0.5, "high": 2, "max": 1}, pricing.EffectiveReasoningEffortMultipliers(resolved.BasePricing))
}
