package anthropic

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPikewayMessagesEndpoint narrows the query exception to the exact account
// REST endpoint while preserving native gateway, counting, and other hosts.
func TestPikewayMessagesEndpoint(t *testing.T) {
	for _, tc := range []struct {
		base string
		path string
		beta bool
	}{
		{"https://api.cloudflare.com/client/v4/accounts/example/ai", "/v1/messages", false},
		{"https://API.CLOUDFLARE.COM:443/client/v4/accounts/example/ai/", "/v1/messages", false},
		{"https://api.cloudflare.com/client/v4/accounts/example/ai", "/v1/messages/count_tokens", true},
		{"https://gateway.ai.cloudflare.com/v1/account/gateway/anthropic", "/v1/messages", true},
		{"https://api.cloudflare.com.example/client/v4/accounts/example/ai", "/v1/messages", true},
		{"http://api.cloudflare.com/client/v4/accounts/example/ai", "/v1/messages", true},
		{"https://api.cloudflare.com/client/v4/accounts/../ai", "/v1/messages", true},
		{"https://api.anthropic.com", "/v1/messages", true},
	} {
		t.Run(tc.base+tc.path, func(t *testing.T) {
			endpoint := PikewayMessagesEndpoint(tc.base, tc.path)
			if tc.beta {
				require.Contains(t, endpoint, "?beta=true")
			} else {
				require.NotContains(t, endpoint, "?")
				require.Contains(t, endpoint, "/v1/messages")
			}
		})
	}
}
