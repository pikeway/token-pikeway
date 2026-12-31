package completion

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing"
)

func TestContextCacheStorageCost(t *testing.T) {
	calculator := billing.NewCalculator(deepSeekPricingCatalog{}, billing.CalculatorOptions{})
	recorder := NewRecorder(Dependencies{Calculator: calculator, Models: recordModels{}}, RecorderOptions{})
	quote := func(tokens int, hours, factor float64) float64 {
		group := &GroupSnapshot{ID: 1}
		result := &Result{Model: "deepseek-chat", UpstreamModel: "gemini-3.8-flash", Usage: TokenUsage{InputTokens: tokens}, CacheStorageTokenHours: hours, UpstreamPriceFactor: factor}
		cost, err := recorder.QuoteContextCache(t.Context(), &Input{Result: result, APIKey: &KeySnapshot{Group: group}, PricingAt: time.Now()})
		require.NoError(t, err)
		return cost
	}
	require.InDelta(t, 0.01+0.02, quote(10_000, 20_000, 0), 1e-9, "input plus storage")
	require.InDelta(t, 0.02, quote(0, 20_000, 0), 1e-9, "storage alone")
	require.InDelta(t, 0.04, quote(0, 20_000, 2), 1e-9, "upstream price factor")
}
