package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	gatewayhealth "github.com/TokenFlux/TokenRouter/internal/gateway/provider/health"
	gatewaytestkit "github.com/TokenFlux/TokenRouter/internal/gateway/testkit"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_openai_capacity_scenario_test.go covers native WS policy and HTTP
// bridge delivery across openai_ws_forwarder_support.go and openai_ws_http_bridge.go.

func TestPikewayOpenAIWSModelCapacityPolicy(t *testing.T) {
	for _, event := range []string{"error", "response.failed"} {
		store := &gatewaytestkit.ErrorPolicyStore{}
		svc := newWSFixture(wsFixtureInputs{health: gatewaytestkit.NewHealthObserver(gatewaytestkit.HealthInput{Store: store})})
		value := pikewayWSModelRuleProvider()
		payload := []byte(`{"type":"` + event + `","error":{"code":"server_is_overloaded","message":"overloaded"},"metadata":"private"}`)
		decision := svc.handleOpenAIWSErrorEventTransientFailure(context.Background(), value, "vendor/gpt-test", nil, payload)
		if event == "response.failed" {
			decision = svc.handleOpenAIWSTerminalTransientFailure(context.Background(), value, "vendor/gpt-test", nil, payload).Decision
		}
		require.True(t, decision.StopScheduling)
		f := (gatewayhealth.OpenAIFailoverPolicy{Health: svc.Output.Health}).NewProviderFailure(value, 503, nil, payload, "overloaded", decision.StopScheduling, true)
		require.False(t, f.RetryableOnSameProvider)
		require.True(t, f.ProviderBlocked)
		require.Len(t, store.ModelRateLimitCalls, 1)
		require.Equal(t, "vendor/gpt-test", store.ModelRateLimitCalls[0].Scope)
		require.NotContains(t, store.ModelRateLimitCalls[0].Reason, "private")
		require.Zero(t, store.TempCalls)
		require.False(t, svc.Output.Health.Runtime.Blocked(value.Record.ID, nil))
	}
}

func TestPikewayOpenAIWSBridgeCapacityRuleOutputBarrier(t *testing.T) {
	for _, output := range []bool{false, true} {
		store := &gatewaytestkit.ErrorPolicyStore{}
		body := "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_test\"}}\n\n"
		if output {
			body += "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"
		}
		body += "data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_test\",\"status\":\"failed\",\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"overloaded\"},\"metadata\":\"private\"}}\n\n"
		upstream := &auxiliaryHTTPRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}}
		svc := newWSFixture(wsFixtureInputs{options: &wsFixtureOptions{}, transport: upstream, health: gatewaytestkit.NewHealthObserver(gatewaytestkit.HealthInput{Store: store})})
		value := pikewayWSModelRuleProvider()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
		payload := []byte(`{"type":"response.create","model":"vendor/gpt-test","input":"hi"}`)
		writes := 0
		result, err := svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, wsHTTPBridgeTurnInput{Provider: value, Token: "test", Payload: payload, PayloadBytes: len(payload), OriginalModel: "vendor/gpt-test", Turn: 1, WriteClient: func([]byte) error { writes++; return nil }})
		if output {
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, 3, writes)
		} else {
			var f *failover.UpstreamFailoverError
			require.ErrorAs(t, err, &f)
			require.False(t, f.RetryableOnSameProvider)
			require.True(t, f.ProviderBlocked)
			require.Nil(t, result)
			require.Zero(t, writes)
		}
		require.Len(t, store.ModelRateLimitCalls, 1)
		require.Zero(t, store.TempCalls)
		require.NotContains(t, store.ModelRateLimitCalls[0].Reason, "private")
	}
}

func TestPikewayOpenAIWSUsageLimitWithoutReset(t *testing.T) {
	for _, event := range []string{"error", "response.failed"} {
		svc := newWSFixture(wsFixtureInputs{})
		value := pikewayWSModelRuleProvider()
		value.Record.Credentials = nil
		payload := []byte(`{"type":"` + event + `","error":{"type":"usage_limit_reached","message":"quota reached"}}`)
		decision := svc.handleOpenAIWSErrorEventTransientFailure(context.Background(), value, "gpt-test", nil, payload)
		if event == "response.failed" {
			decision = svc.handleOpenAIWSTerminalTransientFailure(context.Background(), value, "gpt-test", nil, payload).Decision
		}
		f := (gatewayhealth.OpenAIFailoverPolicy{Health: svc.Output.Health}).NewProviderFailure(value, 429, nil, payload, "quota reached", decision.StopScheduling, true)
		require.False(t, f.RetryableOnSameProvider)
		require.True(t, f.ProviderBlocked)
		require.True(t, f.SameProviderRetryDeadline.IsZero())
		require.True(t, svc.Output.Health.Runtime.Blocked(value.Record.ID, nil))
	}
}

func TestPikewayOpenAIWSBridgeUsageLimitAfterOutput(t *testing.T) {
	body := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n" +
		"data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_quota\",\"status\":\"failed\",\"error\":{\"type\":\"usage_limit_reached\",\"message\":\"quota reached\"}}}\n\n"
	upstream := &auxiliaryHTTPRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}}
	svc := newWSFixture(wsFixtureInputs{options: &wsFixtureOptions{}, transport: upstream})
	value := pikewayWSModelRuleProvider()
	value.Record.Credentials = nil
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	payload := []byte(`{"type":"response.create","model":"vendor/gpt-test","input":"hi"}`)
	writes := 0
	result, err := svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, wsHTTPBridgeTurnInput{Provider: value, Token: "test", Payload: payload, PayloadBytes: len(payload), OriginalModel: "vendor/gpt-test", Turn: 1, WriteClient: func([]byte) error { writes++; return nil }})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 2, writes)
	require.True(t, svc.Output.Health.Runtime.Blocked(value.Record.ID, nil))
}

func TestPikewayOpenAIWSFinalFailurePreservesVeto(t *testing.T) {
	for _, pooled := range []bool{false, true} {
		for _, event := range []string{"error", "response.failed"} {
			store := &gatewaytestkit.ErrorPolicyStore{}
			svc := newWSFixture(wsFixtureInputs{health: gatewaytestkit.NewHealthObserver(gatewaytestkit.HealthInput{Store: store})})
			value := pikewayWSModelRuleProvider()
			payload := []byte(`{"type":"` + event + `","error":{"code":"server_is_overloaded","message":"overloaded"}}`)
			adapter := &wsPassthroughAdapter{service: svc.OpenAIWebSocketExecutor, provider: value}
			var err error
			if pooled {
				stream := &wsStreamAdapter{wsPassthroughAdapter: adapter}
				if event == "error" {
					policy := stream.ErrorDecision(context.Background(), "gpt-test", nil, payload)
					err = stream.RawFailure(503, nil, payload, policy.RetrySame)
				} else {
					policy := stream.TerminalDecision(context.Background(), "gpt-test", nil, payload)
					err = stream.Failure(503, nil, payload, "overloaded", policy.Decision.RetrySame)
				}
			} else {
				err = adapter.BeforeWrite(context.Background(), "gpt-test", payload, false, nil)
			}
			var failure *failover.UpstreamFailoverError
			require.ErrorAs(t, err, &failure)
			require.True(t, failure.ProviderBlocked)
			require.False(t, failure.RetryableOnSameProvider)
			require.Len(t, store.ModelRateLimitCalls, 1)
		}
	}
}

func pikewayWSModelRuleProvider() *gatewayprovider.ExecutionProvider {
	return &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, ID: 9201, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth, Concurrency: 1, Credentials: map[string]any{
		"temp_unschedulable_enabled": true,
		"temp_unschedulable_rules":   []any{map[string]any{"error_code": 503, "keywords": []any{"overloaded"}, "scope": "model", "duration_minutes": 2}},
	}}}
}
