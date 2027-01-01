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
	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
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

// TestGoogleCompatibleEndpointIsDescribed checks that Google's OpenAI-compatible
// endpoint is recognized from the provider, and that OpenAI itself is not.
func TestGoogleCompatibleEndpointIsDescribed(t *testing.T) {
	project := func(baseURL string) google.GenerationRequest {
		record := &providercore.Record{Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{"base_url": baseURL}}
		return capture.ProjectOpenAICompletionResult(&gatewayexecution.Observation{Model: "alias", UpstreamModel: "gemini-4-neon"}, record).GoogleRequest
	}
	require.Equal(t, google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon"}, project("https://generativelanguage.googleapis.com/v1beta/openai"))
	require.Empty(t, project("https://api.openai.com").Surface)
}
