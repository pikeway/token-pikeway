package anthropic

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCountTokensPassthroughSendsEachHeaderOnce forwards client values for the
// two defaulted headers and expects one spelling of each, and defaults without them.
func TestCountTokensPassthroughSendsEachHeaderOnce(t *testing.T) {
	for _, client := range []http.Header{
		{"Content-Type": {"application/json"}, "Anthropic-Version": {"2024-01-01"}}, nil,
	} {
		req, err := BuildCountTokensRequestPassthrough(context.Background(), []byte(`{"model":"m","messages":[]}`), "k", RequestOptions{
			ClientHeaders:  client,
			URL:            func() (string, error) { return "https://example.com/v1/messages/count_tokens", nil },
			BetaOverride:   func() (string, bool) { return "", false },
			ApplyOverrides: func(http.Header) {},
		})
		require.NoError(t, err)
		seen := map[string]int{}
		for key := range req.Header {
			seen[strings.ToLower(key)]++
		}
		require.Equal(t, 1, seen["content-type"])
		require.Equal(t, 1, seen["anthropic-version"])
		if client != nil {
			require.Equal(t, "2024-01-01", GetHeaderRaw(req.Header, "anthropic-version"))
		}
	}
}
