package anthropic

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// pikeway_cloak_official_headers_test.go verifies official header and transport rules.

func TestClaudeCloakOfficialHeadersFirstPartySignals(t *testing.T) {
	promptID := uuid.NewString()
	billing := "x-anthropic-billing-header: cc_version=2.1.346.abc; cc_entrypoint=cli; cc_prompt_id=" + promptID + ";"
	body := []byte(`{"model":"claude-opus-5-5","max_tokens":64,"system":[{"type":"text","text":"` + billing + `"}],"messages":[{"role":"user","content":"hi"}]}`)

	h := http.Header{}
	ApplyClaudeCloakOfficialHeaders(h, ClaudeCloakHeaderInput{
		Body:    body,
		BaseURL: "https://api.anthropic.com/v1/messages?beta=true",
	})
	require.Equal(t, "main", claudeCloakHeaderValue(h, "X-Claude-Code-Request-Class"))
	require.Equal(t, "main", claudeCloakHeaderValue(h, "x-claude-1p-request-class"))
	require.Equal(t, promptID, claudeCloakHeaderValue(h, "X-Claude-Code-Prompt-Id"))
	require.Equal(t, "[]", claudeCloakHeaderValue(h, "X-Claude-Code-Sandy-Plover"))

	// Unconfirmed caller cannot spoof native class hints.
	spoofed := http.Header{
		"x-claude-code-request-class": {"auxiliary"},
		"x-claude-1p-request-class":   {"spoof"},
	}
	h2 := spoofed.Clone()
	ApplyClaudeCloakOfficialHeaders(h2, ClaudeCloakHeaderInput{
		Body:            body,
		BaseURL:         "https://api.anthropic.com",
		IncomingHeaders: spoofed,
	})
	require.Equal(t, "main", claudeCloakHeaderValue(h2, "x-claude-code-request-class"))
	require.Equal(t, "main", claudeCloakHeaderValue(h2, "x-claude-1p-request-class"))

	gw := http.Header{}
	ApplyClaudeCloakOfficialHeaders(gw, ClaudeCloakHeaderInput{
		Body:    body,
		BaseURL: "https://gateway.example.com",
	})
	for _, key := range []string{"x-claude-code-request-class", "x-claude-1p-request-class", "x-claude-code-prompt-id", "x-claude-code-sandy-plover"} {
		require.Empty(t, claudeCloakHeaderValue(gw, key), key)
	}

	// Subagent skips request-class headers but still gets prompt-id and sandy-plover.
	subH := http.Header{"X-Claude-Code-Agent-Id": {"agent-1"}}
	subHeaders := http.Header{"X-Claude-Code-Agent-Id": {"agent-1"}}
	ApplyClaudeCloakOfficialHeaders(subH, ClaudeCloakHeaderInput{
		Body:            body,
		BaseURL:         "https://api.anthropic.com",
		IncomingHeaders: subHeaders,
	})
	require.Empty(t, claudeCloakHeaderValue(subH, "x-claude-code-request-class"))
	require.Empty(t, claudeCloakHeaderValue(subH, "x-claude-1p-request-class"))
	require.Equal(t, promptID, claudeCloakHeaderValue(subH, "x-claude-code-prompt-id"))
	require.Equal(t, "[]", claudeCloakHeaderValue(subH, "x-claude-code-sandy-plover"))

	// Probes, title helpers, native helpers, count_tokens, Uncloak skip synthesis.
	skipInputs := []ClaudeCloakHeaderInput{
		{Body: []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":1,"messages":[{"role":"user","content":"quota"}]}`), BaseURL: "https://api.anthropic.com"},
		{Body: body, BaseURL: "https://api.anthropic.com", IsHelper: true},
		{Body: body, BaseURL: "https://api.anthropic.com", IsCountTokens: true},
		{Body: body, BaseURL: "https://api.anthropic.com", Uncloak: true},
		{Body: body, BaseURL: "https://api.anthropic.com", ExplicitNever: true},
	}
	for _, in := range skipInputs {
		sh := http.Header{}
		ApplyClaudeCloakOfficialHeaders(sh, in)
		require.Empty(t, claudeCloakHeaderValue(sh, "x-claude-code-request-class"))
		require.Empty(t, claudeCloakHeaderValue(sh, "x-claude-code-sandy-plover"))
	}
}

func TestClaudeCloakOfficialHeaders1PRequestClassVersionGate(t *testing.T) {
	body := []byte(`{"model":"claude-opus-5","messages":[{"role":"user","content":"hi"}]}`)
	for _, tc := range []struct {
		version string
		want1P  string
	}{
		{version: "2.1.321", want1P: ""},
		{version: "2.1.344", want1P: ""},
		{version: "2.1.345", want1P: "main"},
		{version: "2.1.346", want1P: "main"},
		{version: "2.1.351", want1P: "main"},
		{version: "2.2.0", want1P: ""},
	} {
		incoming := http.Header{"User-Agent": {"claude-cli/" + tc.version + " (external, cli)"}}
		h := http.Header{"User-Agent": {"claude-cli/" + tc.version + " (external, cli)"}}
		ApplyClaudeCloakOfficialHeaders(h, ClaudeCloakHeaderInput{
			Body:                body,
			BaseURL:             "https://api.anthropic.com",
			IncomingHeaders:     incoming,
			ConfirmedClaudeCode: true,
		})
		require.Equal(t, tc.want1P, claudeCloakHeaderValue(h, "x-claude-1p-request-class"), tc.version)
		require.Equal(t, "main", claudeCloakHeaderValue(h, "x-claude-code-request-class"))
	}
}

func TestClaudeCloakOfficialHeadersGatewayHintsConfirmedOnly(t *testing.T) {
	incoming := http.Header{
		"x-claude-code-request-class":       {"auxiliary"},
		"x-claude-code-agent-type":          {"builtin"},
		"x-claude-code-prev-tool-durations": {"5"},
		"x-claude-code-compaction":          {"false"},
		"x-claude-code-context-compacted":   {"true"},
		"User-Agent":                        {"claude-cli/2.1.346 (external, cli)"},
		"X-Stainless-Async":                 {"async"},
	}
	confirmedH := incoming.Clone()
	ApplyClaudeCloakOfficialHeaders(confirmedH, ClaudeCloakHeaderInput{
		Body:                []byte(`{"model":"claude-opus-5-5"}`),
		BaseURL:             "https://api.anthropic.com",
		IncomingHeaders:     incoming,
		ConfirmedClaudeCode: true,
	})
	require.Equal(t, "auxiliary", claudeCloakHeaderValue(confirmedH, "x-claude-code-request-class"))
	require.Equal(t, "builtin", claudeCloakHeaderValue(confirmedH, "x-claude-code-agent-type"))
	require.Equal(t, "5", claudeCloakHeaderValue(confirmedH, "x-claude-code-prev-tool-durations"))
	require.Equal(t, "false", claudeCloakHeaderValue(confirmedH, "x-claude-code-compaction"))
	require.Equal(t, "true", claudeCloakHeaderValue(confirmedH, "x-claude-code-context-compacted"))
	require.Equal(t, "async", claudeCloakHeaderValue(confirmedH, "X-Stainless-Async"))

	unconfirmedH := incoming.Clone()
	ApplyClaudeCloakOfficialHeaders(unconfirmedH, ClaudeCloakHeaderInput{
		Body:            []byte(`{"model":"claude-opus-5-5"}`),
		BaseURL:         "https://api.anthropic.com",
		IncomingHeaders: incoming,
	})
	require.Empty(t, claudeCloakHeaderValue(unconfirmedH, "x-claude-code-agent-type"))
	require.Empty(t, claudeCloakHeaderValue(unconfirmedH, "x-claude-code-prev-tool-durations"))
	require.Empty(t, claudeCloakHeaderValue(unconfirmedH, "X-Stainless-Async"))
	require.Equal(t, "main", claudeCloakHeaderValue(unconfirmedH, "x-claude-code-request-class"))
}

func TestClaudeCloakOfficialHeadersWireCasingAndOrder(t *testing.T) {
	h := http.Header{
		"User-Agent":               {"claude-cli/2.1.346 (external, cli)"},
		"X-Claude-Code-Session-Id": {"sess-1"},
	}
	ApplyClaudeCloakOfficialHeaders(h, ClaudeCloakHeaderInput{
		Body:            []byte(`{"model":"claude-opus-5-5"}`),
		BaseURL:         "https://api.anthropic.com",
		BetaHeader:      "claude-code-20250219",
		ClientRequestID: "11111111-2222-4333-8444-555555555555",
		ApplyWireCasing: true,
	})
	for _, key := range []string{
		"anthropic-beta", "anthropic-version", "x-app", "x-claude-1p-request-class",
		"x-claude-code-prompt-id", "x-claude-code-request-class", "x-claude-code-sandy-plover",
		"x-client-request-id", "anthropic-dangerous-direct-browser-access",
	} {
		_, ok := h[key]
		require.True(t, ok, "wire key %q missing in %v", key, h)
	}
	_, sessionCanonical := h["X-Claude-Code-Session-Id"]
	require.True(t, sessionCanonical)
	headerKeys := slices.Collect(maps.Keys(h))
	require.Contains(t, headerKeys, "X-Stainless-OS")
	require.NotContains(t, headerKeys, "X-Claude-Code-Request-Class")

	pos := func(name string) int {
		for i, item := range ClaudeCloakMessagesHeaderOrder {
			if item == name {
				return i
			}
		}
		return -1
	}
	require.Greater(t, pos("x-claude-1p-request-class"), pos("x-app"))
	require.Less(t, pos("x-claude-1p-request-class"), pos("x-claude-code-prompt-id"))
	require.Less(t, pos("x-claude-code-prompt-id"), pos("x-claude-code-request-class"))
	require.Less(t, pos("x-claude-code-request-class"), pos("x-claude-code-sandy-plover"))
	require.Less(t, pos("x-claude-code-sandy-plover"), pos("x-client-request-id"))

	for _, name := range ClaudeCloakCountTokensHeaderOrder {
		require.NotEqual(t, "X-Stainless-Timeout", name)
		require.NotEqual(t, "x-claude-code-request-class", name)
	}
}

func TestClaudeCloakOfficialHeadersSDKAndStainlessRules(t *testing.T) {
	for _, tc := range []struct {
		cli     string
		pkg     string
		runtime string
		ok      bool
	}{
		{cli: "2.1.258", pkg: "0.112.1", runtime: "v26.3.0", ok: true},
		{cli: "2.1.280", pkg: "0.112.1", runtime: "v26.3.0", ok: true},
		{cli: "2.1.321", pkg: "0.128.0", runtime: "v26.12.1", ok: true},
		{cli: "2.1.351", pkg: "0.128.0", runtime: "v26.12.1", ok: true},
		{cli: "2.1.999", ok: false},
	} {
		pkg, rt, ok := ClaudeCloakSDKVersionsForBaseline(tc.cli)
		require.Equal(t, tc.ok, ok)
		require.Equal(t, tc.pkg, pkg)
		require.Equal(t, tc.runtime, rt)
	}

	h := http.Header{}
	ApplyClaudeCloakOfficialHeaders(h, ClaudeCloakHeaderInput{Body: []byte(`{"model":"claude-sonnet-5"}`)})
	require.Equal(t, DefaultHeaders["X-Stainless-Package-Version"], h.Get("X-Stainless-Package-Version"))
	require.Equal(t, DefaultHeaders["X-Stainless-Runtime-Version"], h.Get("X-Stainless-Runtime-Version"))
	require.Equal(t, "600", h.Get("X-Stainless-Timeout"))
	require.Equal(t, "0", h.Get("X-Stainless-Retry-Count"))
	require.Equal(t, "node", h.Get("X-Stainless-Runtime"))
	require.Equal(t, "js", h.Get("X-Stainless-Lang"))
	require.Equal(t, "cli", claudeCloakHeaderValue(h, "x-app"))

	h258 := http.Header{}
	ApplyClaudeCloakOfficialHeaders(h258, ClaudeCloakHeaderInput{
		Body:           []byte(`{"model":"claude-sonnet-5"}`),
		PackageVersion: "0.112.1",
		RuntimeVersion: "v26.3.0",
	})
	require.Equal(t, "0.112.1", h258.Get("X-Stainless-Package-Version"))
	require.Equal(t, "v26.3.0", h258.Get("X-Stainless-Runtime-Version"))

	ctH := http.Header{"X-Stainless-Timeout": {"600"}}
	ApplyClaudeCloakOfficialHeaders(ctH, ClaudeCloakHeaderInput{Body: []byte(`{"model":"claude-sonnet-5"}`), IsCountTokens: true})
	require.Empty(t, claudeCloakHeaderValue(ctH, "X-Stainless-Timeout"))
}

func TestClaudeCloakOfficialHeadersHaikuHelperTransport(t *testing.T) {
	base := http.Header{
		"Accept":                                    {"application/json"},
		"Content-Type":                              {"application/json"},
		"X-Stainless-Lang":                          {"js"},
		"X-Stainless-Runtime":                       {"node"},
		"X-Stainless-Retry-Count":                   {"0"},
		"X-Stainless-Timeout":                       {"600"},
		"Anthropic-Version":                         {"2023-06-01"},
		"X-Stainless-Package-Version":               {"0.112.1"},
		"X-Stainless-Runtime-Version":               {"v26.3.0"},
		"X-Stainless-OS":                            {"MacOS"},
		"X-Stainless-Arch":                          {"arm64"},
		"Anthropic-Dangerous-Direct-Browser-Access": {"true"},
	}
	valid := base.Clone()
	valid.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	require.True(t, ClaudeCloakMatchesMeasuredHelperTransport(valid), "empty x-client-request-id accepted")

	withID := valid.Clone()
	withID.Set("x-client-request-id", uuid.NewString())
	require.True(t, ClaudeCloakMatchesMeasuredHelperTransport(withID))

	badID := valid.Clone()
	badID.Set("x-client-request-id", "not-a-uuid")
	require.False(t, ClaudeCloakMatchesMeasuredHelperTransport(badID))

	gzipOnly := valid.Clone()
	gzipOnly.Set("Accept-Encoding", "gzip")
	require.False(t, ClaudeCloakMatchesMeasuredHelperTransport(gzipOnly), "280b: helper uses full compression set")

	asyncH := valid.Clone()
	asyncH.Set("X-Stainless-Async", "async")
	require.False(t, ClaudeCloakMatchesMeasuredHelperTransport(asyncH), "280b: helper never sends X-Stainless-Async")

	// Helper ApplyClaudeCloakOfficialHeaders never synthesizes helper request id on custom gateways.
	h := http.Header{}
	ApplyClaudeCloakOfficialHeaders(h, ClaudeCloakHeaderInput{
		Body:     []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":80}`),
		BaseURL:  "https://gateway.example.com",
		IsHelper: true,
	})
	require.Equal(t, "gzip, deflate, br, zstd", claudeCloakHeaderValue(h, "Accept-Encoding"))
	require.Empty(t, claudeCloakHeaderValue(h, "x-client-request-id"))
	require.Empty(t, claudeCloakHeaderValue(h, "X-Stainless-Async"))
}

func TestClaudeCloakMeasuredHelperBetaProfiles(t *testing.T) {
	core := "oauth-2025-04-20,interleaved-thinking-2025-05-14"
	redactCore := core + ",redact-thinking-2026-02-12,thinking-token-count-2026-05-13,context-management-2025-06-27,prompt-caching-scope-2026-01-05"
	plainCore := core + ",thinking-token-count-2026-05-13,context-management-2025-06-27,prompt-caching-scope-2026-01-05"

	require.Equal(t, ClaudeCloakHelperShapeMinimal, ClaudeCloakMeasuredHelperBetaShape(redactCore))
	require.Equal(t, ClaudeCloakHelperShapeMinimal, ClaudeCloakMeasuredHelperBetaShape(plainCore))
	require.Equal(t, ClaudeCloakHelperShapeStructured, ClaudeCloakMeasuredHelperBetaShape(redactCore+",advisor-tool-2026-03-01,structured-outputs-2025-12-15,cache-diagnosis-2026-04-07"))
	require.Equal(t, ClaudeCloakHelperShapeStructured, ClaudeCloakMeasuredHelperBetaShape(redactCore+",structured-outputs-2025-12-15,fallback-credit-2026-06-01"))
	require.Equal(t, ClaudeCloakHelperShapeStructured, ClaudeCloakMeasuredHelperBetaShape(redactCore+",structured-outputs-2025-12-15"))
	require.Equal(t, ClaudeCloakHelperShapeStructured, ClaudeCloakMeasuredHelperBetaShape(plainCore+",structured-outputs-2025-12-15"))

	title280 := redactCore + ",structured-outputs-2025-12-15,server-side-fallback-2026-06-01,fallback-credit-2026-06-01,cache-diagnosis-2026-04-07"
	require.Equal(t, ClaudeCloakHelperShapeStructured, ClaudeCloakMeasuredHelperBetaShape(title280))
	require.Equal(t, "", ClaudeCloakMeasuredHelperBetaShape(title280+",effort-2025-11-24"), "allowlist stays exact")
}

func TestClaudeCloakUserAgentEntrypointHelpers(t *testing.T) {
	require.Equal(t,
		"claude-cli/2.1.351 (external, sdk-cli)",
		ClaudeCloakUserAgentWithEntrypoint("claude-cli/2.1.351 (external, cli)", "sdk-cli"),
	)
	require.Equal(t,
		"claude-cli/2.1.351 (external, cli, agent-sdk/0.2.1)",
		ClaudeCloakUserAgentWithEntrypoint("claude-cli/2.1.351 (external, cli, agent-sdk/0.2.1)", ""),
	)

	got := ClaudeCloakPreserveEntrypointUserAgent(
		"claude-cli/2.1.333 (external, sdk-ts, agent-sdk/0.4.1)",
		"claude-cli/2.1.346 (external, cli)",
	)
	require.Equal(t, "claude-cli/2.1.346 (external, sdk-ts,agent-sdk/0.4.1)", got)

	sameEntry := ClaudeCloakPreserveEntrypointUserAgent(
		"claude-cli/2.1.340 (external, cli)",
		"claude-cli/2.1.346 (external, cli)",
	)
	require.Equal(t, "claude-cli/2.1.346 (external, cli)", sameEntry)

	invalid := ClaudeCloakPreserveEntrypointUserAgent("curl/8.0", "claude-cli/2.1.346 (external, cli)")
	require.Equal(t, "claude-cli/2.1.346 (external, cli)", invalid)

	body := []byte(`{"model":"claude-sonnet-5","system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.346.abc; cc_entrypoint=sdk-ts;"}]}`)
	require.Equal(t, "sdk-ts", claudeCloakPassthroughEntrypoint(body, nil))
	uaHeaders := http.Header{"User-Agent": {"claude-cli/2.1.346 (external, sdk-py)"}}
	require.Equal(t, "sdk-py", claudeCloakPassthroughEntrypoint([]byte(`{}`), uaHeaders))
	require.Equal(t, "cli", claudeCloakPassthroughEntrypoint([]byte(`{}`), nil))
}
