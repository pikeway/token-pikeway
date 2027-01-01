package openai

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// codex_oauth_cloak_test.go covers configured-over-built-in User-Agent
// precedence, whitespace and control-byte handling, header map canonicalization,
// and preservation of Originator and other headers during OAuth cloaking.

const testCodexBuiltinCloakUA = "codex_cli_rs/0.144.0 (Ubuntu 22.4.0; x86_64) xterm-256color"

func TestResolveCodexOAuthCloakUserAgent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		builtinUA    string
		configuredUA string
		want         string
	}{
		{
			name:         "configured overrides builtin",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: "codex_cli_rs/0.178.0",
			want:         "codex_cli_rs/0.178.0",
		},
		{
			name:         "configured outer whitespace trimmed",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: "  codex_cli_rs/0.178.0  ",
			want:         "codex_cli_rs/0.178.0",
		},
		{
			name:         "empty configured uses builtin",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: "",
			want:         testCodexBuiltinCloakUA,
		},
		{
			name:         "whitespace only configured uses builtin",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: "   \t  ",
			want:         testCodexBuiltinCloakUA,
		},
		{
			name:         "CRLF injection rejected to builtin",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: "evil/1.0\r\nX-Injected: yes",
			want:         testCodexBuiltinCloakUA,
		},
		{
			name:         "newline in blank configured rejected to builtin",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: " \n\t ",
			want:         testCodexBuiltinCloakUA,
		},
		{
			name:         "del control byte rejected to builtin",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: "custom/1.0\x7f",
			want:         testCodexBuiltinCloakUA,
		},
		{
			name:         "builtin returned verbatim when configured blank",
			builtinUA:    "  custom-builtin/9.9  ",
			configuredUA: " ",
			want:         "  custom-builtin/9.9  ",
		},
		{
			name:         "both empty returns empty",
			builtinUA:    "",
			configuredUA: "",
			want:         "",
		},
		{
			name:         "non codex configured string still overrides per pure contract",
			builtinUA:    testCodexBuiltinCloakUA,
			configuredUA: "third-party/2.0",
			want:         "third-party/2.0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, ResolveCodexOAuthCloakUserAgent(tc.builtinUA, tc.configuredUA))
		})
	}
}

func TestApplyCodexOAuthCloakHeaders(t *testing.T) {
	t.Parallel()

	t.Run("overwrites duplicate UA spellings and keeps other headers", func(t *testing.T) {
		t.Parallel()
		headers := map[string][]string{
			"User-Agent":    {"client-third-party/1.0"},
			"user-agent":    {"stale-lowercase/2.0"},
			"Originator":    {"custom-origin"},
			"Authorization": {"Bearer token"},
			"OpenAI-Beta":   {"responses=experimental"},
		}
		ApplyCodexOAuthCloakHeaders(headers, testCodexBuiltinCloakUA, "  codex_cli_rs/0.178.0  ")

		require.Equal(t, []string{"codex_cli_rs/0.178.0"}, headers["User-Agent"])
		_, hasLower := headers["user-agent"]
		require.False(t, hasLower, "noncanonical lowercase user-agent key must be removed")
		require.Equal(t, []string{"custom-origin"}, headers["Originator"])
		require.Equal(t, []string{"Bearer token"}, headers["Authorization"])
		require.Equal(t, []string{"responses=experimental"}, headers["OpenAI-Beta"])
		require.Len(t, headers, 4)
	})

	t.Run("blank configured uses builtin UA", func(t *testing.T) {
		t.Parallel()
		headers := map[string][]string{"User-Agent": {"existing-ua"}}
		ApplyCodexOAuthCloakHeaders(headers, testCodexBuiltinCloakUA, "")
		require.Equal(t, testCodexBuiltinCloakUA, http.Header(headers).Get("User-Agent"))
	})

	t.Run("empty resolved UA leaves existing header untouched", func(t *testing.T) {
		t.Parallel()
		headers := map[string][]string{"User-Agent": {"existing-ua"}}
		ApplyCodexOAuthCloakHeaders(headers, "", "  ")
		require.Equal(t, "existing-ua", http.Header(headers).Get("User-Agent"))
	})

	t.Run("nil map is a no-op", func(t *testing.T) {
		t.Parallel()
		ApplyCodexOAuthCloakHeaders(nil, testCodexBuiltinCloakUA, "codex_cli_rs/0.178.0")
	})
}

func TestApplyCodexOAuthCloakRequestUserAgent(t *testing.T) {
	t.Parallel()

	t.Run("HTTP request keeps originator and replaces UA", func(t *testing.T) {
		t.Parallel()
		req, err := http.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", nil)
		require.NoError(t, err)
		req.Header.Set("User-Agent", "non-codex-client/1.0")
		req.Header.Set("Originator", "non-codex-origin")

		ApplyCodexOAuthCloakRequestUserAgent(req, testCodexBuiltinCloakUA, "codex_cli_rs/0.178.0")
		require.Equal(t, "codex_cli_rs/0.178.0", req.Header.Get("User-Agent"))
		require.Equal(t, "non-codex-origin", req.Header.Get("Originator"))
	})

	t.Run("SSE accept header preserved when configured UA blank", func(t *testing.T) {
		t.Parallel()
		headers := http.Header{
			"User-Agent": {"client/1.0"},
			"Accept":     {"text/event-stream"},
		}
		ApplyCodexOAuthCloakHeaders(headers, testCodexBuiltinCloakUA, "")
		require.Equal(t, testCodexBuiltinCloakUA, headers.Get("User-Agent"))
		require.Equal(t, "text/event-stream", headers.Get("Accept"))
	})

	t.Run("nil request is a no-op", func(t *testing.T) {
		t.Parallel()
		ApplyCodexOAuthCloakRequestUserAgent(nil, testCodexBuiltinCloakUA, "codex_cli_rs/0.178.0")
	})
}

func TestConfiguredOAuthCloakUserAgent(t *testing.T) {
	t.Run("explicit callback overrides global setting", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(func() string { return "codex_cli_rs/0.175.0" })
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		require.Equal(t, "codex-tui/0.180.0", ConfiguredOAuthCloakUserAgent(func() string { return "  codex-tui/0.180.0  " }))
	})

	t.Run("blank explicit callback falls back to global explicit setting", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(func() string { return "  codex_cli_rs/0.175.0  " })
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		require.Equal(t, "codex_cli_rs/0.175.0", ConfiguredOAuthCloakUserAgent(func() string { return " \t " }))
		require.Equal(t, "codex_cli_rs/0.175.0", ConfiguredOAuthCloakUserAgent(nil))
	})

	t.Run("fallback defaults are not explicit configuration", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(func() string { return clientmeta.CodexBrowserUserAgent })
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		require.Empty(t, ConfiguredOAuthCloakUserAgent(nil))

		SetCodexCanonicalUserAgentResolver(func() string { return clientmeta.CodexCLIUserAgent })
		require.Empty(t, ConfiguredOAuthCloakUserAgent(nil))

		SetCodexCanonicalUserAgentResolver(nil)
		require.Empty(t, ConfiguredOAuthCloakUserAgent(nil))
	})

	t.Run("control bytes in explicit callback rejected to global explicit setting", func(t *testing.T) {
		SetCodexCanonicalUserAgentResolver(func() string { return "codex_cli_rs/0.175.0" })
		t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
		require.Equal(t, "codex_cli_rs/0.175.0", ConfiguredOAuthCloakUserAgent(func() string { return "evil/1.0\r\nX: y" }))
	})
}

func TestApplyCodexOAuthCloakIdentity(t *testing.T) {
	t.Run("api key requests are untouched", func(t *testing.T) {
		headers := http.Header{"User-Agent": {"existing-ua"}, "Originator": {"existing-origin"}}
		ApplyCodexOAuthCloakIdentity(headers, false, "codex_cli_rs/0.178.0")
		require.Equal(t, "existing-ua", headers.Get("User-Agent"))
		require.Equal(t, "existing-origin", headers.Get("Originator"))
	})

	t.Run("nil headers are a no-op", func(t *testing.T) {
		ApplyCodexOAuthCloakIdentity(nil, true, "codex_cli_rs/0.178.0")
	})

	SetCodexCanonicalUserAgentResolver(nil)
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })

	cases := []struct {
		name       string
		userAgent  string
		originator string
		configured string
		wantUA     string
		wantOrig   string
	}{
		{
			name:       "configured official UA overrides and pairs originator",
			userAgent:  "existing-ua",
			originator: "existing-origin",
			configured: "  codex_cli_rs/0.178.0  ",
			wantUA:     "codex_cli_rs/0.178.0",
			wantOrig:   "codex_cli_rs",
		},
		{
			name:       "configured nonofficial UA keeps builtin originator",
			userAgent:  "codex_vscode/1.0.0",
			originator: "codex_vscode",
			configured: "third-party/2.0",
			wantUA:     "third-party/2.0",
			wantOrig:   clientmeta.CodexDefaultOriginator,
		},
		{
			name:       "configured control bytes rejected to builtin pair",
			userAgent:  "curl/8.0",
			originator: "custom",
			configured: "evil/1.0\r\nX: y",
			wantUA:     clientmeta.CodexCLIUserAgent,
			wantOrig:   clientmeta.CodexDefaultOriginator,
		},
		{
			name:       "blank configured preserves official variant and repairs originator",
			userAgent:  "codex_vscode/1.2.3 (Mac OS X; arm64)",
			originator: "codex-tui",
			configured: "   ",
			wantUA:     "codex_vscode/1.2.3 (Mac OS X; arm64)",
			wantOrig:   "codex_vscode",
		},
		{
			name:       "blank configured masks non-Codex UA to builtin pair",
			userAgent:  "curl/8.0",
			originator: "curl",
			wantUA:     clientmeta.CodexCLIUserAgent,
			wantOrig:   clientmeta.CodexDefaultOriginator,
		},
		{
			name:       "missing originator without configured UA skips pairing",
			userAgent:  "curl/8.0",
			originator: "",
			wantUA:     "curl/8.0",
			wantOrig:   "",
		},
		{
			name:       "missing originator with configured UA sets UA without synthesizing originator",
			userAgent:  "curl/8.0",
			originator: "",
			configured: "codex_cli_rs/0.178.0",
			wantUA:     "codex_cli_rs/0.178.0",
			wantOrig:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.userAgent != "" {
				headers.Set("User-Agent", tc.userAgent)
			}
			if tc.originator != "" {
				headers.Set("Originator", tc.originator)
			}
			ApplyCodexOAuthCloakIdentity(headers, true, tc.configured)
			require.Equal(t, tc.wantUA, headers.Get("User-Agent"))
			require.Equal(t, tc.wantOrig, headers.Get("Originator"))
		})
	}
}
