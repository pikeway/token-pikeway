package billing

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
)

// provider_stats_test.go checks calculator-level provider-stats cost helpers
// for free versus unpriced catalog entries.

type providerStatsCatalogStub struct {
	entry *pricing.CatalogModelPricing
}

func (s providerStatsCatalogStub) GetModelPricing(_ string) *pricing.CatalogModelPricing {
	return s.entry
}

func (s providerStatsCatalogStub) ForceUpdate() error {
	return nil
}

// TestModelFileStatsCost_DistinguishesFreeCatalogFromUnpriced verifies that an
// explicitly priced free catalog model returns &0 for positive token usage so
// callers do not fall back to the user charge, while empty usage and unpriced
// entries still return nil.
func TestModelFileStatsCost_DistinguishesFreeCatalogFromUnpriced(t *testing.T) {
	freeCalc := NewCalculator(providerStatsCatalogStub{
		entry: &pricing.CatalogModelPricing{
			Source: "models.dev",
		},
	}, CalculatorOptions{})

	require.Nil(t, freeCalc.modelFileStatsCostAtWithCatalogTime("free-model", pricing.UsageTokens{}, "", "", "", time.Time{}, true, true))

	gotFree := freeCalc.modelFileStatsCostAtWithCatalogTime("free-model", pricing.UsageTokens{InputTokens: 100}, "", "", "", time.Time{}, true, true)
	require.NotNil(t, gotFree)
	require.Zero(t, *gotFree)

	unpricedCalc := NewCalculator(providerStatsCatalogStub{
		entry: &pricing.CatalogModelPricing{
			Source: string(pricing.PricingSourceUnpriced),
		},
	}, CalculatorOptions{})
	require.Nil(t, unpricedCalc.modelFileStatsCostAtWithCatalogTime("unpriced-model", pricing.UsageTokens{InputTokens: 100}, "", "", "", time.Time{}, true, true))
}

// TestModelFileStatsCostLongContextExemption removes only the catalog
// surcharge from provider expense.
func TestModelFileStatsCostLongContextExemption(t *testing.T) {
	calculator := NewCalculator(providerStatsCatalogStub{entry: &pricing.CatalogModelPricing{
		InputCostPerToken: 1, OutputCostPerToken: 1,
		LongContextInputTokenThreshold: 100, LongContextInputCostMultiplier: 2, LongContextOutputCostMultiplier: 2,
	}}, CalculatorOptions{})
	tokens := pricing.UsageTokens{InputTokens: 200, OutputTokens: 10}
	for longContext, want := range map[bool]float64{true: 420, false: 210} {
		cost := calculator.modelFileStatsCostAtWithCatalogTime("model", tokens, "", "", "", time.Time{}, true, longContext)
		require.NotNil(t, cost)
		require.Equal(t, want, *cost)
	}
}
