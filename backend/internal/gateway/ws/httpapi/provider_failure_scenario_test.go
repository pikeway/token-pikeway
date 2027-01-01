package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/health"
	gatewayws "github.com/TokenFlux/TokenRouter/internal/gateway/ws"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// WS provider failures use close status, disabled-store mode and HTTP retry
// policy to select different recovery actions. These scenarios retain
// diagnostic body and headers while checking that OAuth rate-limit retries
// receive a deadline and bounded delay, unlike ordinary API Key 429 behavior.

// TestPassthroughDialNetworkFailureSwitchesProvider dials without ever receiving
// an HTTP answer. Network faults must switch providers, while a departed client
// must not.
func TestPassthroughDialNetworkFailureSwitchesProvider(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	target := &gatewayprovider.ExecutionProvider{Record: providercore.Record{ID: 906, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey}}
	adapter := &wsPassthroughAdapter{service: newWSFixture(wsFixtureInputs{}).OpenAIWebSocketExecutor, provider: target}
	for _, tt := range []struct {
		name     string
		ctx      context.Context
		err      error
		switches bool
	}{
		{"refused", t.Context(), syscall.ECONNREFUSED, true},
		{"handshake timeout", t.Context(), fmt.Errorf("dial: %w", context.DeadlineExceeded), true},
		{"client left", canceled, context.Canceled, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := adapter.DialFailure(tt.ctx, "gpt-5", gatewayws.DialResult{}, tt.err)
			failure, ok := errors.AsType[*failover.UpstreamFailoverError](err)
			require.Equal(t, tt.switches, ok, "%v", err)
			if ok {
				require.Equal(t, http.StatusBadGateway, failure.StatusCode)
				require.Equal(t, capability.PlatformOpenAI, failure.Platform)
				require.False(t, failure.RetryableOnSameProvider)
			}
		})
	}
}

// TestOpenAIWSRateLimitFailoverError_OAuthKeepsSameProviderDeadline compares
// OAuth and API Key 429 failures with a Retry-After header. OAuth retains
// a same-provider deadline, but a long Retry-After prevents replay; API Key
// has neither, and OAuth diagnostics retain the original body and header.
func TestOpenAIWSRateLimitFailoverError_OAuthKeepsSameProviderDeadline(t *testing.T) {
	svc := newWSFixture(wsFixtureInputs{})
	headers := http.Header{"Retry-After": []string{"30"}}
	body := []byte(`{"error":{"type":"rate_limit_error","message":"limited"}}`)

	oauthErr := (health.OpenAIFailoverPolicy{Health: svc.Output.Health}).NewProviderFailure(&gatewayprovider.ExecutionProvider{
		Record: providercore.Record{
			LoadLocation: time.LoadLocation, ID: 904,
			Platform: capability.PlatformOpenAI,
			Type:     capability.ProviderTypeOAuth,
		},
	}, http.StatusTooManyRequests, headers, body, strings.TrimSpace("limited"), false, false)
	require.True(t, oauthErr.RetryableOnSameProvider)
	require.False(t, oauthErr.SameProviderRetryDeadline.IsZero())
	require.Equal(t, 30*time.Second, oauthErr.RetryFailure().SameProviderRetryDelay)
	_, allowed := failover.ProviderRetries{}.Reserve(t.Context(), 1, oauthErr.RetryFailure(), 3)
	require.False(t, allowed)
	require.Equal(t, body, oauthErr.ResponseBody)
	require.Equal(t, "30", http.Header(oauthErr.ResponseHeaders).Get("Retry-After"))

	apiKeyErr := (health.OpenAIFailoverPolicy{Health: svc.Output.Health}).NewProviderFailure(&gatewayprovider.ExecutionProvider{
		Record: providercore.Record{
			LoadLocation: time.LoadLocation, ID: 905,
			Platform: capability.PlatformOpenAI,
			Type:     capability.ProviderTypeAPIKey,
		},
	}, http.StatusTooManyRequests, headers, body, strings.TrimSpace("limited"), false, false)
	require.False(t, apiKeyErr.RetryableOnSameProvider)
	require.True(t, apiKeyErr.SameProviderRetryDeadline.IsZero())
	require.Zero(t, apiKeyErr.SameProviderRetryDelay)
}
