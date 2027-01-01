package completion

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
)

// geminiPrices holds the standard and Priority prices of Gemini 4 Neon and the
// standard prices of an older model.
type geminiPrices struct{}

// GetModelPricing returns the published price of a fixture model.
func (geminiPrices) GetModelPricing(model string) *pricing.CatalogModelPricing {
	switch model {
	case "gemini-4-neon":
		return &pricing.CatalogModelPricing{
			InputCostPerToken: 3e-6, OutputCostPerToken: 15e-6, CacheReadInputTokenCost: 0.15e-6,
			InputCostPerTokenPriority: 5.4e-6, OutputCostPerTokenPriority: 27e-6, CacheReadInputTokenCostPriority: 0.27e-6,
			SupportsServiceTier: true,
		}
	case "gemini-3.7-pro":
		return &pricing.CatalogModelPricing{InputCostPerToken: 2e-6, OutputCostPerToken: 12e-6, CacheReadInputTokenCost: 0.2e-6}
	}
	return nil
}

// ForceUpdate keeps the fixture prices.
func (geminiPrices) ForceUpdate() error { return nil }

// TestRecordEstimatedCacheWrite records the same prompt through both accounting
// layouts. From the start date the uncached input of a long prompt costs 1.25
// times the input rate, the row says that the count is estimated, and the token
// total never changes.
func TestRecordEstimatedCacheWrite(t *testing.T) {
	start := pricing.GeminiCacheWriteStart
	sent := func(at time.Time) google.GenerationRequest {
		return google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: at}
	}
	priority := "priority"
	refused := sent(start)
	refused.CacheWriteOff = true
	vertexCarbon := google.GenerationRequest{Surface: google.VertexSurface, Model: "gemini-4-carbon", SentAt: start}
	for _, tc := range []struct {
		name             string
		model            string
		request          google.GenerationRequest
		uncached, cached int
		tier             *string
		estimated        bool
		cost             float64 // of 1,000 output tokens and the whole prompt, in USD
	}{
		{name: "before the date", request: sent(start.Add(-time.Second)), uncached: 20000, cached: 10000, cost: 0.06 + 0.0015 + 0.015},
		{name: "from the date", request: sent(start), uncached: 20000, cached: 10000, estimated: true, cost: 0.075 + 0.0015 + 0.015},
		{name: "no cache hit", request: sent(start), uncached: 20000, estimated: true, cost: 0.075 + 0.015},
		{name: "short prompt", request: sent(start), uncached: 4095, cost: 4095*3e-6 + 0.015},
		{name: "shortest cached prompt", request: sent(start), uncached: 96, cached: 4000, estimated: true, cost: 96*3.75e-6 + 0.0006 + 0.015},
		{name: "fully cached", request: sent(start), cached: 20000, cost: 0.003 + 0.015},
		{name: "priority", request: sent(start), uncached: 20000, cached: 10000, tier: &priority, estimated: true, cost: 0.135 + 0.0027 + 0.027},
		{name: "client refused writes", request: refused, uncached: 20000, cost: 0.06 + 0.015},
		{name: "relay, subscription or Interactions", uncached: 20000, cost: 0.06 + 0.015},
		{name: "model without a write price on Vertex", request: vertexCarbon, uncached: 20000, cost: 0.06 + 0.015},
		{name: "older model", model: "gemini-3.7-pro", request: google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-3.7-pro", SentAt: start}, uncached: 20000, cost: 0.04 + 0.012},
	} {
		for _, inclusive := range []bool{false, true} {
			name := tc.name + "/disjoint"
			if inclusive {
				name = tc.name + "/inclusive"
			}
			t.Run(name, func(t *testing.T) {
				model := tc.model
				if model == "" {
					model = "gemini-4-neon"
				}
				_, funds, logs, input, events := recordFixture()
				// A late worker must not move a request across the start date.
				recorder := NewRecorder(Dependencies{Calculator: billing.NewCalculator(geminiPrices{}, billing.CalculatorOptions{}), Funds: funds, Models: recordModels{}, Logs: logs, Effects: recordEffects{events}},
					RecorderOptions{DefaultMultiplier: 1, Now: func() time.Time { return start.Add(time.Hour) }})
				input.Result = &Result{Model: model, UpstreamModel: model, ServiceTier: tc.tier, GoogleRequest: tc.request, Usage: TokenUsage{InputTokens: tc.uncached, OutputTokens: 1000, CacheReadInputTokens: tc.cached}}
				input.PricingAt = start.Add(time.Hour)
				if inclusive {
					input.Result.Usage.InputTokens += tc.cached
				} else {
					input.Result.Accounting = protocol.InputDisjoint
				}
				require.NoError(t, recorder.Record(t.Context(), input))
				require.Len(t, logs.rows, 1)
				row := logs.rows[0]
				require.Equal(t, tc.estimated, row.CacheWriteEstimated)
				written := 0
				if tc.estimated {
					written = tc.uncached
				}
				require.Equal(t, []int{tc.uncached - written, written, written, tc.cached}, []int{row.InputTokens, row.CacheCreationTokens, row.CacheCreation5mTokens, row.CacheReadTokens})
				require.Equal(t, tc.uncached+tc.cached+1000, row.InputTokens+row.CacheCreationTokens+row.CacheReadTokens+row.OutputTokens)
				require.Nil(t, row.CacheWriteAnomaly)
				require.InDelta(t, tc.cost, row.TotalCost, 1e-12)
				require.InDelta(t, tc.cost, row.ActualCost, 1e-12)
				require.InDelta(t, tc.cost, funds.command.BillableAmountUSD, 1e-12)
			})
		}
	}
}

// TestRecordKeepsReportedCacheWrite checks that a count from the upstream always
// replaces the estimate, should Google start to report one.
func TestRecordKeepsReportedCacheWrite(t *testing.T) {
	_, funds, logs, input, events := recordFixture()
	recorder := NewRecorder(Dependencies{Calculator: billing.NewCalculator(geminiPrices{}, billing.CalculatorOptions{}), Funds: funds, Models: recordModels{}, Logs: logs, Effects: recordEffects{events}}, RecorderOptions{DefaultMultiplier: 1})
	input.Result = &Result{
		Model:         "gemini-4-neon",
		GoogleRequest: google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: pricing.GeminiCacheWriteStart},
		Accounting:    protocol.InputDisjoint,
		Usage:         TokenUsage{InputTokens: 15000, CacheCreationInputTokens: 5000, CacheCreation5mTokens: 5000},
	}
	require.NoError(t, recorder.Record(t.Context(), input))
	row := logs.rows[0]
	require.False(t, row.CacheWriteEstimated)
	require.Equal(t, 15000, row.InputTokens)
	require.Equal(t, 5000, row.CacheCreationTokens)
}

// TestRecordEstimatedCacheWriteMultiplier applies a group rate of 2 once.
func TestRecordEstimatedCacheWriteMultiplier(t *testing.T) {
	_, funds, logs, input, events := recordFixture()
	recorder := NewRecorder(Dependencies{Calculator: billing.NewCalculator(geminiPrices{}, billing.CalculatorOptions{}), Funds: funds, Models: recordModels{}, Logs: logs, Effects: recordEffects{events}}, RecorderOptions{DefaultMultiplier: 2})
	input.Result = &Result{
		Model:         "gemini-4-neon",
		GoogleRequest: google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: pricing.GeminiCacheWriteStart},
		Usage:         TokenUsage{InputTokens: 20000},
	}
	require.NoError(t, recorder.Record(t.Context(), input))
	row := logs.rows[0]
	require.InDelta(t, 0.075, row.TotalCost, 1e-12)
	require.InDelta(t, 0.15, row.ActualCost, 1e-12)
	require.InDelta(t, row.TotalCost, row.CacheCreationCost, 1e-12)
}
