package routing

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	billingpricing "github.com/TokenFlux/TokenRouter/internal/billing/pricing"
)

// pikeway_reasoning_test.go verifies fixed-effort input and user-only token pricing.

// TestReasoningEffortValidation checks the fixed effort vocabulary and user-only token scope.
func TestReasoningEffortValidation(t *testing.T) {
	for _, effort := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		require.NoError(t, CheckBillingModeRequirements(billingpricing.ModelPricingEntry{ReasoningEffortMultipliers: map[string]float64{effort: 1}}))
	}
	for _, effort := range []string{"", "HIGH", "continuous", "unknown"} {
		require.Error(t, CheckBillingModeRequirements(billingpricing.ModelPricingEntry{ReasoningEffortMultipliers: map[string]float64{effort: 1}}))
	}
	for _, factor := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		require.Error(t, CheckBillingModeRequirements(billingpricing.ModelPricingEntry{ReasoningEffortMultipliers: map[string]float64{"high": factor}}))
	}
	for _, mode := range []billingpricing.BillingMode{billingpricing.BillingModeImage, billingpricing.BillingModeVideo, billingpricing.BillingModePerRequest} {
		require.Error(t, CheckBillingModeRequirements(billingpricing.ModelPricingEntry{BillingMode: mode, PerRequestPrice: new(1.0), ReasoningEffortMultipliers: map[string]float64{"high": 2}}))
	}
	require.Error(t, (PricingConfigValidation{}).ProviderStatsPricing([]billingpricing.ModelPricingEntry{{ReasoningEffortMultipliers: map[string]float64{"high": 2}}}))
	require.Error(t, (PricingConfigValidation{}).PricingEntries([]billingpricing.ModelPricingEntry{{Models: []string{"source"}, ReferenceModel: "target", ReasoningEffortMultipliers: map[string]float64{"high": 2}}}))
}
