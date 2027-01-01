package ws

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	upstreamopenai "github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// headers_test.go covers WebSocket handshake construction, including OAuth
// cloaking identity alignment after overrides and API-key isolation.

func TestBuildWSHeaders_OAuthCloakIdentityAfterOverrides(t *testing.T) {
	newOptions := func(oauth bool) WSHeaderOptions {
		return WSHeaderOptions{
			Token: "ws-token",
			ResolveSession: func() (string, string) {
				return "session-1", "conv-1"
			},
			InboundHeaders: func() http.Header { return http.Header{"User-Agent": {"curl/8.0"}} },
			UserAgent:      func() string { return "curl/8.0" },
			ApplyWSUserAgent: func(h http.Header) {
				h.Set("user-agent", "curl/8.0")
			},
			ResponsesRequestOptions: upstreamopenai.ResponsesRequestOptions{
				UsesCodex:             func() bool { return oauth },
				APIKeyID:              func() int64 { return 7 },
				IsolateSession:        func(_ int64, value string) string { return "isolated-" + value },
				ApplyProviderIdentity: func(http.Header) {},
				ApplyFingerprint:      func(http.Header) {},
				ProviderHeaders:       func(context.Context, http.Header) error { return nil },
				Originator:            func() string { return clientmeta.CodexDefaultOriginator },
				OverrideHeaders:       func(http.Header) {},
				BetaFeatures:          func(http.Header) {},
				RoutingHint:           func(http.Header, []byte) {},
				Diagnostics:           func(http.Header, []byte) {},
			},
		}
	}

	t.Run("OAuth handshake non-Codex UA receives official pair", func(t *testing.T) {
		upstreamopenai.SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { upstreamopenai.SetCodexCanonicalUserAgentResolver(nil) })
		headers, err := BuildWSHeaders(t.Context(), newOptions(true))
		require.NoError(t, err)
		require.Equal(t, clientmeta.CodexCLIUserAgent, headers.Get("User-Agent"))
		require.Equal(t, clientmeta.CodexDefaultOriginator, headers.Get("Originator"))
	})

	t.Run("OAuth override UA after pairing is replaced by configured UA", func(t *testing.T) {
		upstreamopenai.SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { upstreamopenai.SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true)
		options.OverrideHeaders = func(h http.Header) { h.Set("User-Agent", "override-agent/9.0") }
		options.OAuthCloakUserAgent = func() string { return " codex_cli_rs/0.178.0 " }

		headers, err := BuildWSHeaders(t.Context(), options)
		require.NoError(t, err)
		require.Equal(t, "codex_cli_rs/0.178.0", headers.Get("User-Agent"))
		require.Equal(t, "codex_cli_rs", headers.Get("Originator"))
	})

	t.Run("OAuth official variant UA from UserAgent reader is preserved", func(t *testing.T) {
		upstreamopenai.SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { upstreamopenai.SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true)
		options.UserAgent = func() string { return "codex_vscode/1.2.3" }
		options.ApplyWSUserAgent = func(h http.Header) { h.Set("user-agent", "codex_vscode/1.2.3") }

		headers, err := BuildWSHeaders(t.Context(), options)
		require.NoError(t, err)
		require.Equal(t, "codex_vscode/1.2.3", headers.Get("User-Agent"))
		require.Equal(t, "codex_vscode", headers.Get("Originator"))
	})

	t.Run("API key handshake UA is untouched by OAuth cloaking overrides", func(t *testing.T) {
		callbackCalls := 0
		options := newOptions(false)
		options.OverrideHeaders = func(h http.Header) { h.Set("User-Agent", "api-key-ws/1.0") }
		options.OAuthCloakUserAgent = func() string { callbackCalls++; return "codex_cli_rs/0.178.0" }

		headers, err := BuildWSHeaders(t.Context(), options)
		require.NoError(t, err)
		require.Equal(t, "api-key-ws/1.0", headers.Get("User-Agent"))
		require.Zero(t, callbackCalls)
	})
}
