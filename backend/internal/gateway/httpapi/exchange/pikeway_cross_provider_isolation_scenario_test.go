package exchange

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	billingtestkit "github.com/TokenFlux/TokenRouter/internal/billing/testkit"
	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/catalogue"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	provideradapter "github.com/TokenFlux/TokenRouter/internal/provider/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	openaiupstream "github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_cross_provider_isolation_scenario_test.go covers cross-provider credential/header isolation,
// alias pricing attribution, and compact plus Observation state isolation across text_pricing.go,
// compact_execution.go, observation.go, and provider header/model mapping helpers.

func TestCrossProviderCredentialHeaderIsolationScenario(t *testing.T) {
	type received struct {
		auth      string
		apiKey    string
		accountID string
		scope     string
		path      string
	}
	openSeen := make(chan received, 1)
	anthSeen := make(chan received, 1)
	openSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openSeen <- received{r.Header.Get("Authorization"), r.Header.Get("x-api-key"), r.Header.Get("chatgpt-account-id"), r.Header.Get("X-Scope"), r.URL.Path}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"open"}`))
	}))
	defer openSrv.Close()
	anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		anthSeen <- received{r.Header.Get("Authorization"), r.Header.Get("x-api-key"), r.Header.Get("chatgpt-account-id"), r.Header.Get("X-Scope"), r.URL.Path}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"anth"}`))
	}))
	defer anthSrv.Close()

	openRec := &providercore.Record{
		ID: 11, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth,
		Credentials: map[string]any{
			"access_token": "openai-oauth-secret", "chatgpt_account_id": "chatgpt-account-11",
			"header_override_enabled": true,
			"header_overrides":        map[string]any{"Authorization": "Bearer forged", "x-api-key": "forged-key", "X-Scope": "openai"},
		},
	}
	anthRec := &providercore.Record{
		ID: 22, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeAPIKey,
		Credentials: map[string]any{
			"api_key": "anthropic-api-secret", "base_url": anthSrv.URL,
			"header_override_enabled": true,
			"header_overrides":        map[string]any{"Authorization": "Bearer forged-anth", "x-api-key": "forged-anth-key", "X-Scope": "anthropic"},
		},
	}

	openHeaders := http.Header{}
	provideradapter.ApplyProviderHeaderOverrides(openRec, openHeaders)
	openHeaders.Set("Authorization", "Bearer "+openRec.GetCredential("access_token"))
	openaiupstream.SetChatGPTAccountHeaders(openHeaders, openRec.GetChatGPTAccountID(), openRec.IsChatGPTAccountFedRAMP())
	require.Equal(t, "Bearer openai-oauth-secret", openHeaders.Get("Authorization"))
	require.Empty(t, openHeaders.Get("X-Scope"), "OpenAI OAuth does not admit header overrides")

	reqA, err := http.NewRequestWithContext(context.Background(), http.MethodPost, openSrv.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5.6-luna"}`))
	require.NoError(t, err)
	reqA.Header = openHeaders
	respA, err := openSrv.Client().Do(reqA)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, respA.Body)
	require.NoError(t, respA.Body.Close())

	anthHeaders := http.Header{}
	provideradapter.ApplyProviderHeaderOverrides(anthRec, anthHeaders)
	anthHeaders.Set("x-api-key", anthRec.GetCredential("api_key"))
	require.Empty(t, anthHeaders.Get("Authorization"))
	require.Empty(t, anthHeaders.Get("chatgpt-account-id"))

	reqB, err := http.NewRequestWithContext(context.Background(), http.MethodPost, anthSrv.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-5"}`))
	require.NoError(t, err)
	reqB.Header = anthHeaders
	respB, err := anthSrv.Client().Do(reqB)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, respB.Body)
	require.NoError(t, respB.Body.Close())

	gotOpen, gotAnth := <-openSeen, <-anthSeen
	require.Equal(t, "Bearer openai-oauth-secret", gotOpen.auth)
	require.Empty(t, gotOpen.apiKey)
	require.Equal(t, "chatgpt-account-11", gotOpen.accountID)
	require.Empty(t, gotOpen.scope)
	require.Equal(t, "/v1/responses", gotOpen.path)

	require.Empty(t, gotAnth.auth)
	require.Equal(t, "anthropic-api-secret", gotAnth.apiKey)
	require.Empty(t, gotAnth.accountID)
	require.Equal(t, "anthropic", gotAnth.scope)
	require.Equal(t, "/v1/messages", gotAnth.path)

	openTarget := providercore.ProtocolTarget{Record: &providercore.Record{Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{"base_url": openSrv.URL}}, Protocol: protocol.ProtocolOpenAIChatCompletions}
	require.Contains(t, openTarget.BaseURL(), openSrv.URL)
	require.NotContains(t, openTarget.GetOpenAIBaseURL(), anthSrv.URL)
}

func TestCrossProviderAliasPricingAndCompactScenario(t *testing.T) {
	prices := textPricingFixture(t)
	key := &apikey.APIKey{GroupID: billingtestkit.GroupID()}
	for _, tc := range []struct {
		id       int64
		upstream string
		wantErr  bool
	}{
		{id: 101, upstream: "gpt-5.6-luna", wantErr: false},
		{id: 102, upstream: "private-unpriced-alias-target", wantErr: true},
	} {
		record := &providercore.Record{
			ID: tc.id, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey,
			Credentials: map[string]any{"model_mapping": map[string]any{"shared-alias": tc.upstream}},
		}
		mapping := routing.GroupMappingResult{MappedModel: "shared-alias", BillingModelSource: routing.BillingModelSourceUpstream}
		plan := routing.Plan(routing.PlanInput{GroupID: key.GroupID, RequestedModel: "shared-alias", GroupMapping: mapping})
		ctx := requeststate.WithRoutePlan(context.Background(), plan)
		gotModel, _, err := ResolveTextModelPricing(ctx, prices, key, gatewayprovider.NewExecutionProvider(record), "shared-alias", "shared-alias", nil, protocol.ProtocolOpenAIResponses)
		require.Equal(t, tc.upstream, gotModel, "billing identity must follow this attempt's concrete upstream model")
		if tc.wantErr {
			require.ErrorIs(t, err, pricing.ErrModelPricingUnavailable)
		} else {
			require.NoError(t, err)
		}
	}

	compactExec := &CompactExecutor{Models: catalogue.CompactModels{Default: "gpt-5.4"}}
	compactA := gatewayprovider.NewExecutionProvider(&providercore.Record{
		Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey,
		Credentials: map[string]any{"compact_model_mapping": map[string]any{"gpt-5.5": "provider-a-compact"}},
	})
	compactB := gatewayprovider.NewExecutionProvider(&providercore.Record{
		Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"gpt-5.4": "provider-b-global-compact"}},
	})
	require.Equal(t, "provider-a-compact", compactExec.ResolveModel(compactA, "gpt-5.5"))
	require.Equal(t, "provider-b-global-compact", compactExec.ResolveModel(compactB, "gpt-5.5"))
	require.NotEqual(t, "provider-a-compact", compactExec.ResolveModel(compactB, "gpt-5.5"))

	anthropicCompact := gatewayprovider.NewExecutionProvider(&providercore.Record{
		Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeAPIKey,
	})
	require.Empty(t, compactExec.ResolveModel(anthropicCompact, "gpt-5.5"), "global OpenAI compact fallback must not leak to an undeclaring non-OpenAI provider")
}

func TestCrossProviderObservationEvidenceIsolationScenario(t *testing.T) {
	obsOpenAI := &gatewayexecution.Observation{
		ModelIdentity:   gatewayexecution.ModelIdentity{Model: "public-alias", UpstreamModel: "gpt-5.6-luna", BillingModel: "gpt-5.6-luna"},
		Accounting:      protocol.InputInclusive,
		UsageState:      protocol.UsageValid,
		UpstreamHeaders: http.Header{"X-Provider": []string{"openai"}},
	}
	obsOpenAI.Usage.InputTokens = 120
	obsOpenAI.Usage.CacheReadInputTokens = 40
	snapA := obsOpenAI.Snapshot(nil)
	obsOpenAI.UpstreamHeaders["X-Provider"][0] = "anthropic"
	require.Equal(t, "openai", snapA.UpstreamHeaders["X-Provider"][0])
	require.Equal(t, protocol.InputInclusive, snapA.Usage.Accounting)

	native := protocol.TokenUsage{InputTokens: 80, CacheReadInputTokens: 30, CacheCreationInputTokens: 10}
	obsAnthropic := &gatewayexecution.Observation{
		ModelIdentity: gatewayexecution.ModelIdentity{Model: "public-alias", UpstreamModel: "claude-sonnet-4-5"},
		Accounting:    protocol.InputDisjoint,
		UsageState:    protocol.UsageValid,
		NativeUsage:   &native,
	}
	obsAnthropic.Usage.InputTokens = 999
	evidenceB := obsAnthropic.TokenEvidence()
	require.Equal(t, protocol.InputDisjoint, evidenceB.Accounting)
	require.Equal(t, 80, evidenceB.Tokens.InputTokens)
	require.Equal(t, 30, evidenceB.Tokens.CacheReadInputTokens)
	require.NotEqual(t, snapA.Usage.Tokens.InputTokens, evidenceB.Tokens.InputTokens)
}
