package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_error_evidence_test.go checks error-only overload evidence and typed
// quota exhaustion independently of reset timing.

func TestPikewayCapacityRuleBody(t *testing.T) {
	for _, payload := range []string{
		`{"error":{"code":"slow_down","message":"overloaded","metadata":"private","output":"private"},"output":"private"}`,
		`{"response":{"error":{"code":"slow_down","message":"overloaded","instructions":"private"},"output":"private"},"metadata":"private"}`,
		`{"code":"slow_down","message":"overloaded","instructions":"private","metadata":"private"}`,
	} {
		body := CapacityRuleBody([]byte(payload))
		require.JSONEq(t, `{"error":{"code":"slow_down","message":"overloaded"}}`, string(body))
		require.NotContains(t, string(body), "private")
	}
	require.JSONEq(t, `{"error":{}}`, string(CapacityRuleBody([]byte(`{"output":"slow_down","metadata":"overloaded"}`))))
	require.Equal(t, "Server is overloaded", string(CapacityRuleBody([]byte("Server is overloaded"))))
}

func TestPikewayUsageLimitReachedEvidence(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"error":{"type":"usage_limit_reached"}}`, true},
		{`{"error":{"code":" USAGE_LIMIT_REACHED "}}`, true},
		{`{"response":{"error":{"type":"usage_limit_reached"}}}`, true},
		{`{"response":{"error":{"code":"usage_limit_reached"}}}`, true},
		{`{"error":{"type":"rate_limit_exceeded","message":"usage_limit_reached"}}`, false},
		{`{"output":{"error":{"type":"usage_limit_reached"}},"metadata":{"code":"usage_limit_reached"}}`, false},
		{`{"type":"usage_limit_reached"}`, false},
		{`{"error":{"type":["usage_limit_reached"]}}`, false},
		{`{"error":{"type":"usage_limit_reached"}`, false},
		{`usage_limit_reached`, false},
	} {
		require.Equal(t, tc.want, IsUsageLimitReachedError([]byte(tc.body)), tc.body)
	}
}
