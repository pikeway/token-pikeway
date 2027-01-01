package health

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
)

// TestClassifyOpenAIAPIKeyHealthFailureExclusions compares a
// provider-attributed 502 with shared, request-scoped, authentication, and
// same-provider retry failures. Only the ordinary provider failure qualifies
// for the API Key health classification.
func TestClassifyOpenAIAPIKeyHealthFailureExclusions(t *testing.T) {
	tests := []struct {
		name     string // health classification case label
		err      error  // forwarding failure under evaluation
		eligible bool   // expected provider health eligibility
	}{
		{name: "provider attributed 502", err: &failover.UpstreamFailoverError{StatusCode: http.StatusBadGateway}, eligible: true},
		{name: "request scoped capacity", err: &failover.UpstreamFailoverError{StatusCode: 529, RequestScopedTransient: true}},
		{name: "provider scoped overload", err: &failover.UpstreamFailoverError{StatusCode: 529, Scope: failover.GatewayFailureScopeShared}},
		{name: "dedicated same provider retry", err: &failover.UpstreamFailoverError{StatusCode: http.StatusTooManyRequests, RetryableOnSameProvider: true}},
		{name: "credential disable path", err: &failover.UpstreamFailoverError{StatusCode: http.StatusUnauthorized, Stage: failover.GatewayFailureStageProviderAuth, Scope: failover.GatewayFailureScopeProvider}},
		{name: "client request", err: &failover.UpstreamFailoverError{StatusCode: http.StatusBadRequest}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, eligible := ClassifyOpenAIAPIKeyHealthFailure(tt.err)
			require.Equal(t, tt.eligible, eligible)
		})
	}
}

// TestShouldFailoverOpenAIResponseModelAndTimeout permits a switch when this
// provider timed out or does not serve the model, and keeps an ordinary client
// error with the caller.
func TestShouldFailoverOpenAIResponseModelAndTimeout(t *testing.T) {
	missing := []byte(`{"error":{"message":"unknown provider for model gpt-5.4"}}`)
	require.True(t, ShouldFailoverOpenAIResponse(http.StatusBadRequest, "", missing))
	require.True(t, ShouldFailoverOpenAIResponse(http.StatusRequestTimeout, "", nil))
	require.False(t, ShouldFailoverOpenAIResponse(http.StatusBadRequest, "", []byte(`{"error":{"message":"invalid temperature"}}`)))
}

// TestEventRetryAfterReachesFailover covers an error event that carries its
// headers in the payload. A real response header wins.
func TestEventRetryAfterReachesFailover(t *testing.T) {
	for _, body := range []string{
		`{"type":"error","headers":{"retry-after":"17"},"error":{"code":"server_is_overloaded"}}`,
		`{"type":"error","error":{"code":"server_is_overloaded","headers":{"Retry-After":17}}}`,
		`{"type":"response.failed","response":{"error":{"code":"server_is_overloaded","headers":{"Retry-After":"17"}}}}`,
	} {
		require.Equal(t, "17", NewOpenAIUpstreamFailure(nil, http.StatusServiceUnavailable, nil, []byte(body), "", false).ResponseHeaders["Retry-After"][0], body)
		headers := http.Header{"Retry-After": {"3"}}
		require.Equal(t, "3", NewOpenAIUpstreamFailure(nil, http.StatusServiceUnavailable, headers, []byte(body), "", false).ResponseHeaders["Retry-After"][0], body)
	}
}

// TestSharedSubscriptionLimitSwitchesProvider covers a used-up shared
// subscription that OpenAI reports as an HTTP 400 invalid request.
func TestSharedSubscriptionLimitSwitchesProvider(t *testing.T) {
	body := []byte(`{"error":{"type":"invalid_request_error","code":"subscription_sharing_usage_limit_exceeded","message":"The ChatGPT user has reached their Subscription Sharing usage limit."}}`)
	require.True(t, ShouldFailoverOpenAIResponse(http.StatusBadRequest, "", body))
	require.Equal(t, http.StatusTooManyRequests, NewOpenAIUpstreamFailure(nil, http.StatusBadRequest, nil, body, "", false).StatusCode)
}
