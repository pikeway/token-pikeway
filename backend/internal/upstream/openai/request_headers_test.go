package openai

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// TestEnsureOpenAIRemoteCompactionV2BetaFeature supplies absent, existing,
// other-token, and multiline capability headers. It checks exact-token
// retention and addition of the V2 token while preserving other declared
// capabilities.
func TestEnsureOpenAIRemoteCompactionV2BetaFeature(t *testing.T) {
	t.Run("absent_sets_feature", func(t *testing.T) {
		h := http.Header{}
		EnsureRemoteCompactionV2Header(h)
		require.Equal(t, "remote_compaction_v2", h.Get("x-codex-beta-features"))
	})

	t.Run("present_unchanged", func(t *testing.T) {
		h := http.Header{}
		h.Set("x-codex-beta-features", "responses_websockets_v2, remote_compaction_v2")
		EnsureRemoteCompactionV2Header(h)
		require.Equal(t, "responses_websockets_v2, remote_compaction_v2", h.Get("x-codex-beta-features"))
	})

	t.Run("other_tokens_merged", func(t *testing.T) {
		h := http.Header{}
		h.Set("x-codex-beta-features", "responses_websockets_v2")
		EnsureRemoteCompactionV2Header(h)
		require.Equal(t, "responses_websockets_v2,remote_compaction_v2", h.Get("x-codex-beta-features"))
	})

	t.Run("multi_line_values_merged_single_line", func(t *testing.T) {
		h := http.Header{}
		h.Add("x-codex-beta-features", "feature_a")
		h.Add("x-codex-beta-features", "feature_b")
		EnsureRemoteCompactionV2Header(h)
		require.Equal(t, []string{"feature_a,feature_b,remote_compaction_v2"}, h.Values("x-codex-beta-features"))
	})
}

// TestAppendOpenAIResponsesRequestPathSuffixRefusesUnsafeSuffix supplies
// traversal, query-bearing, and compact suffixes to one Responses base URL.
// Unsafe values must retain the base while compact appends successfully.
func TestAppendOpenAIResponsesRequestPathSuffixRefusesUnsafeSuffix(t *testing.T) {
	// Unsafe suffixes leave the base URL unchanged.
	require.Equal(t, "https://chatgpt.com/backend-api/codex/responses", AppendResponsesPathSuffix("https://chatgpt.com/backend-api/codex/responses", "/../../x"))
	require.Equal(t, "https://chatgpt.com/backend-api/codex/responses", AppendResponsesPathSuffix("https://chatgpt.com/backend-api/codex/responses", "/?a=b"))
	require.Equal(t, "https://chatgpt.com/backend-api/codex/responses"+"/compact", AppendResponsesPathSuffix("https://chatgpt.com/backend-api/codex/responses", "/compact"))
}

func TestBuildResponsesRequest_OAuthCloakIdentityAfterOverrides(t *testing.T) {
	newOptions := func(oauth bool, forward http.Header) ResponsesRequestOptions {
		return ResponsesRequestOptions{
			URL: "https://chatgpt.com/backend-api/codex/responses",
			Authenticate: func(context.Context) (http.Header, error) {
				return http.Header{"Authorization": {"Bearer token"}}, nil
			},
			ProviderHeaders:         func(context.Context, http.Header) error { return nil },
			ForwardHeaders:          func() http.Header { return forward },
			UsesCodex:               func() bool { return oauth },
			IsCompact:               func() bool { return false },
			ForceCodexCLI:           func() bool { return false },
			AllowHeader:             func(name string) bool { return name == "user-agent" },
			GuardTurnState:          func(http.Header) {},
			MessagesBridge:          func([]byte) bool { return false },
			Originator:              func() string { return clientmeta.CodexDefaultOriginator },
			CompactSession:          func() string { return "" },
			APIKeyID:                func() int64 { return 1 },
			IsolateSession:          func(_ int64, value string) string { return value },
			ApplyUserAgent:          func(*http.Request) {},
			ApplyProviderIdentity:   func(http.Header) {},
			ApplyFingerprint:        func(http.Header) {},
			OverrideHeaders:         func(h http.Header) { h.Set("User-Agent", "override-third-party/1.0") },
			FinalizeProviderHeaders: func(http.Header) {},
			BetaFeatures:            func(http.Header) {},
			RoutingHint:             func(http.Header, []byte) {},
			Diagnostics:             func(http.Header, []byte) {},
		}
	}

	t.Run("SSE OAuth override UA is re-aligned and originator paired", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, http.Header{"User-Agent": {"curl/8.0"}})
		sawRoutingUA, sawRoutingOrigin := "", ""
		options.RoutingHint = func(h http.Header, _ []byte) {
			sawRoutingUA, sawRoutingOrigin = h.Get("User-Agent"), h.Get("Originator")
		}

		req, err := BuildResponsesRequest(t.Context(), []byte(`{"input":"hi"}`), "", options)
		require.NoError(t, err)
		require.Equal(t, clientmeta.CodexCLIUserAgent, req.Header.Get("User-Agent"))
		require.Equal(t, clientmeta.CodexDefaultOriginator, req.Header.Get("Originator"))
		require.Equal(t, "text/event-stream", req.Header.Get("Accept"))
		require.Equal(t, req.Header.Get("User-Agent"), sawRoutingUA)
		require.Equal(t, req.Header.Get("Originator"), sawRoutingOrigin)
	})

	t.Run("messages bridge keeps intentionally absent originator", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, http.Header{"User-Agent": {"curl/8.0"}})
		options.MessagesBridge = func([]byte) bool { return true }
		options.OverrideHeaders = func(http.Header) {}
		options.OAuthCloakUserAgent = func() string { return "codex_cli_rs/0.178.0" }

		req, err := BuildResponsesRequest(t.Context(), []byte(`{"input":"hi"}`), "", options)
		require.NoError(t, err)
		require.Equal(t, "codex_cli_rs/0.178.0", req.Header.Get("User-Agent"))
		require.Empty(t, req.Header.Get("Originator"))
	})

	t.Run("explicit OAuthCloakUserAgent overrides override UA and pairs originator", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, nil)
		options.OAuthCloakUserAgent = func() string { return "  codex_cli_rs/0.178.0  " }

		req, err := BuildResponsesRequest(t.Context(), []byte(`{"input":"hi"}`), "", options)
		require.NoError(t, err)
		require.Equal(t, "codex_cli_rs/0.178.0", req.Header.Get("User-Agent"))
		require.Equal(t, "codex_cli_rs", req.Header.Get("Originator"))
	})

	t.Run("explicit nonofficial OAuthCloakUserAgent keeps builtin originator", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(nil)
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, nil)
		options.OAuthCloakUserAgent = func() string { return "  custom-agent/2.0  " }

		req, err := BuildResponsesRequest(t.Context(), []byte(`{"input":"hi"}`), "", options)
		require.NoError(t, err)
		require.Equal(t, "custom-agent/2.0", req.Header.Get("User-Agent"))
		require.Equal(t, clientmeta.CodexDefaultOriginator, req.Header.Get("Originator"))
	})

	t.Run("admin explicit global UA setting applies when callback absent", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(func() string { return " codex_cli_rs/0.175.0 " })
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, nil)

		req, err := BuildResponsesRequest(t.Context(), []byte(`{"input":"hi"}`), "", options)
		require.NoError(t, err)
		require.Equal(t, "codex_cli_rs/0.175.0", req.Header.Get("User-Agent"))
		require.Equal(t, "codex_cli_rs", req.Header.Get("Originator"))
	})

	t.Run("default browser fallback does not mask official variant client UA", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(func() string { return clientmeta.CodexBrowserUserAgent })
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		options := newOptions(true, http.Header{"User-Agent": {"codex_vscode/1.2.3"}})
		options.OverrideHeaders = func(http.Header) {}
		options.Originator = func() string { return clientmeta.CodexDefaultOriginator }

		req, err := BuildResponsesRequest(t.Context(), []byte(`{"input":"hi"}`), "", options)
		require.NoError(t, err)
		require.Equal(t, "codex_vscode/1.2.3", req.Header.Get("User-Agent"))
		require.Equal(t, "codex_vscode", req.Header.Get("Originator"))
	})

	t.Run("API key requests never read or apply OAuth UA overrides", func(t *testing.T) {
		callbackCalls := 0
		options := newOptions(false, http.Header{"User-Agent": {"client-agent/3.0"}})
		options.OAuthCloakUserAgent = func() string { callbackCalls++; return "codex_cli_rs/0.178.0" }
		options.OverrideHeaders = func(h http.Header) {
			h.Set("User-Agent", "api-key-override/1.0")
			h.Set("originator", "custom-origin")
		}

		req, err := BuildResponsesRequest(t.Context(), []byte(`{"input":"hi"}`), "", options)
		require.NoError(t, err)
		require.Equal(t, "api-key-override/1.0", req.Header.Get("User-Agent"))
		require.Equal(t, "custom-origin", req.Header.Get("Originator"))
		require.Zero(t, callbackCalls)
	})
}
