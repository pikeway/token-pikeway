package openai

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// request_passthrough_test.go covers passthrough Responses construction policy,
// including final OAuth User-Agent cloaking alignment and API-key isolation.

func TestBuildPassthroughRequest_OAuthCloakIdentityAfterOverrides(t *testing.T) {
	newOptions := func(oauth bool, forward http.Header) PassthroughRequestOptions {
		return PassthroughRequestOptions{
			ResponsesRequestOptions: ResponsesRequestOptions{
				URL: "https://chatgpt.com/backend-api/codex/responses",
				Authenticate: func(context.Context) (http.Header, error) {
					return http.Header{"Authorization": {"Bearer token"}}, nil
				},
				ProviderHeaders:         func(context.Context, http.Header) error { return nil },
				ForwardHeaders:          func() http.Header { return forward },
				UsesCodex:               func() bool { return oauth },
				IsCompact:               func() bool { return false },
				ForceCodexCLI:           func() bool { return false },
				GuardTurnState:          func(http.Header) {},
				CompactSession:          func() string { return "" },
				APIKeyID:                func() int64 { return 1 },
				IsolateSession:          func(_ int64, value string) string { return value },
				ApplyUserAgent:          func(*http.Request) {},
				ApplyProviderIdentity:   func(http.Header) {},
				ApplyFingerprint:        func(http.Header) {},
				OverrideHeaders:         func(http.Header) {},
				FinalizeProviderHeaders: func(http.Header) {},
				BetaFeatures:            func(http.Header) {},
				RoutingHint:             func(http.Header, []byte) {},
				Diagnostics:             func(http.Header, []byte) {},
			},
			AllowTimeoutHeaders:    func() bool { return false },
			AllowPassthroughHeader: func(name string, _ bool) bool { return name == "user-agent" || name == "originator" },
			MatchedOriginator:      func() string { return "" },
		}
	}

	t.Run("OAuth override UA after pairing is masked to official pair", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, http.Header{"User-Agent": {"curl/8.0"}, "originator": {"curl"}})
		options.OverrideHeaders = func(h http.Header) { h.Set("User-Agent", "override-agent/1.0") }

		req, err := BuildPassthroughRequest(t.Context(), []byte(`{"input":"hi"}`), options)
		require.NoError(t, err)
		require.Equal(t, clientmeta.CodexCLIUserAgent, req.Header.Get("User-Agent"))
		require.Equal(t, clientmeta.CodexDefaultOriginator, req.Header.Get("Originator"))
	})

	t.Run("OAuth explicit OAuthCloakUserAgent overrides client and override UA", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, http.Header{"User-Agent": {"codex_vscode/1.2.3"}, "originator": {"codex_vscode"}})
		options.OAuthCloakUserAgent = func() string { return " codex_cli_rs/0.178.0 " }

		req, err := BuildPassthroughRequest(t.Context(), []byte(`{"input":"hi"}`), options)
		require.NoError(t, err)
		require.Equal(t, "codex_cli_rs/0.178.0", req.Header.Get("User-Agent"))
		require.Equal(t, "codex_cli_rs", req.Header.Get("Originator"))
	})

	t.Run("OAuth official variant client UA remains preserved and paired", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(func() string { return clientmeta.CodexBrowserUserAgent })
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		const tuiUA = "codex-tui/0.140.2 (Mac OS X 14.0; arm64) iTerm (codex-tui; 0.140.2)"
		options := newOptions(true, http.Header{"User-Agent": {tuiUA}, "originator": {"codex_cli_rs"}})
		options.ApplyUserAgent = func(req *http.Request) {
			// Mirror gateway UA policy setting a canonical value first; inbound passthrough UA
			// selection is captured through ForwardHeaders in this fixture.
			req.Header.Set("User-Agent", tuiUA)
		}

		req, err := BuildPassthroughRequest(t.Context(), []byte(`{"input":"hi"}`), options)
		require.NoError(t, err)
		require.Equal(t, tuiUA, req.Header.Get("User-Agent"))
		require.Equal(t, "codex-tui", req.Header.Get("Originator"))
	})

	t.Run("API key passthrough UA is preserved without reading OAuth overrides", func(t *testing.T) {
		callbackCalls := 0
		options := newOptions(false, http.Header{"User-Agent": {"curl/8.0"}})
		options.OAuthCloakUserAgent = func() string { callbackCalls++; return "codex_cli_rs/0.178.0" }
		options.OverrideHeaders = func(h http.Header) { h.Set("User-Agent", "api-key-agent/1.0") }

		req, err := BuildPassthroughRequest(t.Context(), []byte(`{"input":"hi"}`), options)
		require.NoError(t, err)
		require.Equal(t, "api-key-agent/1.0", req.Header.Get("User-Agent"))
		require.Zero(t, callbackCalls)
	})
}
