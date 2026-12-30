package exchange

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	gatewayhealth "github.com/TokenFlux/TokenRouter/internal/gateway/provider/health"
	gatewaytestkit "github.com/TokenFlux/TokenRouter/internal/gateway/testkit"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_openai_capacity_scenario_test.go covers HTTP health and SSE terminal
// recovery across openai_response_errors.go and openai_response_stream_errors.go.

func TestPikewayOpenAIHTTPAndSSECapacityRules(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, scope := range []string{"model", "provider", ""} {
			store := &gatewaytestkit.ErrorPolicyStore{}
			observer := newHTTPHealthFixture(store, &responsesFixtureOptions{}, nil, providercore.HealthOptions{}, nil)
			svc := newResponsesFixture(responsesFixtureInputs{health: observer})
			value := &gatewayprovider.ExecutionProvider{Record: providercore.Record{ID: 9101, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth, Credentials: map[string]any{
				"temp_unschedulable_enabled": true,
				"temp_unschedulable_rules":   []any{map[string]any{"error_code": 503, "keywords": []any{"overloaded"}, "scope": scope, "duration_minutes": 2}},
			}}}
			body := []byte(`{"error":{"code":"server_is_overloaded","message":"overloaded"},"metadata":"private"}`)
			blocked := false
			if stream {
				body = []byte(`{"type":"response.failed","response":{"error":{"code":"server_is_overloaded","message":"overloaded"},"output":"private"},"metadata":"private"}`)
				failure := svc.Output.NewStreamPolicyFailureWithModel(nil, value, false, "", nil, body, "overloaded", nil, "vendor/gpt-test")
				blocked = failure.ProviderBlocked
				require.Equal(t, scope != "model", failure.RetryableOnSameProvider)
			} else {
				d := gatewayhealth.ApplyOpenAIResponseHealth(context.Background(), svc.Output.Health, value, 503, nil, body, false, "vendor/gpt-test")
				failure := (gatewayhealth.OpenAIFailoverPolicy{Health: svc.Output.Health}).NewProviderFailure(value, 503, nil, body, "overloaded", d.StopScheduling, false)
				blocked = failure.ProviderBlocked
				require.Equal(t, scope != "model", failure.RetryableOnSameProvider)
			}
			require.Equal(t, scope == "model", blocked)
			require.Zero(t, store.TempCalls)
			require.Zero(t, store.SetErrCalls)
			require.False(t, svc.Output.Health.Runtime.Blocked(value.Record.ID, nil))
			if scope == "model" {
				require.Len(t, store.ModelRateLimitCalls, 1)
				require.Equal(t, "vendor/gpt-test", store.ModelRateLimitCalls[0].Scope)
				require.NotContains(t, store.ModelRateLimitCalls[0].Reason, "private")
			} else {
				require.Empty(t, store.ModelRateLimitCalls)
			}
		}
	}
}

func TestPikewayOpenAIUsageLimitRetainsStreamFallback(t *testing.T) {
	svc := newResponsesFixture(responsesFixtureInputs{})
	value := &gatewayprovider.ExecutionProvider{Record: providercore.Record{ID: 9103, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}}
	body := []byte(`{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","message":"quota reached"}}}`)
	failure, _ := svc.Output.ApplyStreamFailurePolicy(context.Background(), value, "gpt-test", nil, body, "quota reached")
	require.Equal(t, 429, failure.Status)
	require.True(t, svc.Output.Health.Runtime.Blocked(value.Record.ID, nil))
}

func TestPikewayOpenAIUsageLimitHTTPAndSSE(t *testing.T) {
	for _, stream := range []bool{false, true} {
		svc := newResponsesFixture(responsesFixtureInputs{})
		value := &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, ID: 9102, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}}
		body := []byte(`{"error":{"type":"usage_limit_reached","message":"quota reached"}}`)
		if stream {
			body = []byte(`{"type":"response.failed","response":{"error":{"code":"usage_limit_reached","message":"quota reached"}}}`)
		}
		if stream {
			failure := svc.Output.NewStreamPolicyFailureWithModel(nil, value, false, "", http.Header{"X-Codex-Primary-Reset-After-Seconds": []string{"604800"}}, body, "quota reached", nil, "gpt-test")
			require.Equal(t, 429, failure.StatusCode)
			require.True(t, failure.ProviderBlocked)
			require.False(t, failure.RetryableOnSameProvider)
			require.True(t, failure.SameProviderRetryDeadline.IsZero())
		} else {
			d := gatewayhealth.ApplyOpenAIResponseHealth(context.Background(), svc.Output.Health, value, 429, nil, body, false, "gpt-test")
			failure := (gatewayhealth.OpenAIFailoverPolicy{Health: svc.Output.Health}).NewProviderFailure(value, 429, nil, body, "quota reached", d.StopScheduling, false)
			require.True(t, failure.ProviderBlocked)
			require.False(t, failure.RetryableOnSameProvider)
		}
		require.True(t, svc.Output.Health.Runtime.Blocked(value.Record.ID, nil))
	}
}
