package capture_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	billingtestkit "github.com/TokenFlux/TokenRouter/internal/billing/testkit"
	"github.com/TokenFlux/TokenRouter/internal/gateway/completion"
	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/capture"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestClaudeUsageSpeedDrivesFastBilling compares otherwise identical Claude
// usage with and without a fast Speed value. Captured fast usage produces
// twice the base actual cost and maps to the priority service tier.
func TestClaudeUsageSpeedDrivesFastBilling(t *testing.T) {
	billing := billingtestkit.Calculator(nil, nil)
	svc := completion.NewRecorder(completion.Dependencies{Calculator: billing, Prices: billingtestkit.PriceResolver(nil, billing)}, completion.RecorderOptions{DefaultMultiplier: 1})

	groupID := int64(11)
	apiKey := &apikey.APIKey{GroupID: &groupID, Group: &routing.Group{ID: groupID}}
	provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeAPIKey}}
	base := &gatewayexecution.NativeResult{Usage: protocol.TokenUsage{InputTokens: 1000, OutputTokens: 100}, Model: "claude-opus-4-8"}
	fast := *base
	fast.Usage.Speed = "fast"

	baseCost := svc.CalculateTokenCost(context.Background(), capture.ProjectMessagesCompletionResult(base, gatewayprovider.ExecutionCompletionRecord(provider)), capture.ProjectCompletionKey(apiKey), capture.ProjectCompletionProvider(gatewayprovider.ExecutionCompletionRecord(provider)), "claude-opus-4-8", "claude-opus-4-8", "", "", 1, nil)
	fastCost := svc.CalculateTokenCost(context.Background(), capture.ProjectMessagesCompletionResult(&fast, gatewayprovider.ExecutionCompletionRecord(provider)), capture.ProjectCompletionKey(apiKey), capture.ProjectCompletionProvider(gatewayprovider.ExecutionCompletionRecord(provider)), "claude-opus-4-8", "claude-opus-4-8", "", "", 1, nil)
	// Allow floating-point roundoff while checking the exact twofold Fast multiplier.
	require.InDelta(t, baseCost.ActualCost*2, fastCost.ActualCost, 1e-12)
	require.Equal(t, openai.ServiceTierPriority, completion.ClaudeServiceTier(fast.Usage.Speed))
}

// TestVertexUpstreamPricing prices one Gemini answer with two search queries. The
// eu endpoint adds ten percent to the default price only, and the queries cost
// money only when the group sets a search price.
func TestVertexUpstreamPricing(t *testing.T) {
	const model = "gemini-3.7-flash"
	const input, configured = 1e-6, 3e-6
	calculator := billingtestkit.Calculator(nil, map[string]*pricing.ModelPricing{model: {InputPricePerToken: input}})
	charge := func(platform, location string, resolver *billing.PriceResolver, searchPrice *float64) float64 {
		record := &providercore.Record{Platform: platform, Type: capability.ProviderTypeServiceAccount, Credentials: map[string]any{"location": location}}
		result := capture.ProjectMessagesCompletionResult(&gatewayexecution.NativeResult{Model: model, UpstreamModel: model, SearchCount: 2, Usage: protocol.TokenUsage{InputTokens: 1000}}, record)
		key := capture.ProjectCompletionKey(&apikey.APIKey{Group: &routing.Group{ID: 11}})
		key.Group.SearchPricePer1k = searchPrice
		recorder := completion.NewRecorder(completion.Dependencies{Calculator: calculator, Prices: resolver}, completion.RecorderOptions{DefaultMultiplier: 1})
		return recorder.CalculateRecordUsageCost(t.Context(), result, key, capture.ProjectCompletionProvider(record), model, model, "", "", 1, 1, nil).ActualCost
	}
	defaults := billingtestkit.PriceResolver(nil, calculator)
	cards := billingtestkit.SharedPriceResolver(calculator, 11, pricing.BillingSettings{}, []pricing.ModelPricingEntry{{Models: []string{model}, BillingMode: pricing.BillingModeToken, InputPrice: new(configured)}})
	free, paid := 0.0, 14.0
	gemini := capability.PlatformGemini
	require.InDelta(t, 1000*input*1.1, charge(gemini, "eu", defaults, nil), 1e-12)
	require.InDelta(t, 1000*input, charge(gemini, "global", defaults, nil), 1e-12)
	require.InDelta(t, 1000*configured, charge(gemini, "eu", cards, nil), 1e-12)
	require.InDelta(t, 1000*input, charge(gemini, "global", defaults, &free), 1e-12)
	require.InDelta(t, 1000*input+2*paid/1000, charge(gemini, "global", defaults, &paid), 1e-12)
}

// TestHostedWebSearchPricing charges the searches OpenAI and Anthropic report only
// when the group sets a search price, and ignores the same field elsewhere.
func TestHostedWebSearchPricing(t *testing.T) {
	const model = "m"
	const input = 1e-6
	calculator := billingtestkit.Calculator(nil, map[string]*pricing.ModelPricing{model: {InputPricePerToken: input}})
	recorder := completion.NewRecorder(completion.Dependencies{Calculator: calculator, Prices: billingtestkit.PriceResolver(nil, calculator)}, completion.RecorderOptions{DefaultMultiplier: 1})
	searches := protocol.ServerToolUse{WebSearch: 2}
	native := func(record *providercore.Record) *completion.Result {
		return capture.ProjectMessagesCompletionResult(&gatewayexecution.NativeResult{Model: model, Usage: protocol.TokenUsage{InputTokens: 1000, ServerToolUse: searches}}, record)
	}
	forwarded := func(record *providercore.Record) *completion.Result {
		return capture.ProjectOpenAICompletionResult(&gatewayexecution.Observation{Model: model, Usage: openai.ForwardUsage{InputTokens: 1000, ServerToolUse: searches}}, record)
	}
	paid := 10.0
	for _, tt := range []struct {
		name     string
		platform string
		project  func(*providercore.Record) *completion.Result
		price    *float64
		searches float64
	}{
		{"anthropic without price", capability.PlatformAnthropic, native, nil, 0},
		{"anthropic", capability.PlatformAnthropic, native, &paid, 2},
		{"openai without price", capability.PlatformOpenAI, forwarded, nil, 0},
		{"openai", capability.PlatformOpenAI, forwarded, &paid, 2},
		{"compatible provider", capability.PlatformZhipu, native, &paid, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			record := &providercore.Record{Platform: tt.platform, Type: capability.ProviderTypeAPIKey}
			key := capture.ProjectCompletionKey(&apikey.APIKey{Group: &routing.Group{ID: 11}})
			key.Group.SearchPricePer1k = tt.price
			cost := recorder.CalculateRecordUsageCost(t.Context(), tt.project(record), key, capture.ProjectCompletionProvider(record), model, model, "", "", 1, 1, nil)
			require.InDelta(t, 1000*input+tt.searches*paid/1000, cost.ActualCost, 1e-12)
		})
	}
}

// TestGoogleCompatibleEndpointIsDescribed checks that Google's OpenAI-compatible
// endpoint is recognized from the provider, and that OpenAI itself is not.
func TestGoogleCompatibleEndpointIsDescribed(t *testing.T) {
	project := func(baseURL string) protocol.GoogleRequest {
		record := &providercore.Record{Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{"base_url": baseURL}}
		return capture.ProjectOpenAICompletionResult(&gatewayexecution.Observation{Model: "alias", UpstreamModel: "gemini-4-neon"}, record).GoogleRequest
	}
	require.Equal(t, protocol.GoogleRequest{Surface: protocol.GoogleGeminiAPI, Model: "gemini-4-neon"}, project("https://generativelanguage.googleapis.com/v1beta/openai"))
	require.Empty(t, project("https://api.openai.com").Surface)
}
