package anthropic

import (
	"encoding/json"
	"net/http"
	"testing"
)

const pikewayTestHelperUserID = `{"device_id":"0000000000000000000000000000000000000000000000000000000000000000","account_uuid":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","session_id":"11111111-2222-4333-8444-555555555555"}`

func pikewayTitle280Beta() string {
	return pikewayClaudeCloakHelperBetaProfile(true,
		"structured-outputs-2025-12-15",
		"server-side-fallback-2026-06-01",
		"fallback-credit-2026-06-01",
		"cache-diagnosis-2026-04-07",
	)
}

func pikewayHelperHeaders(betaProfile string) http.Header {
	return http.Header{
		"Accept":            {"application/json"},
		"Accept-Encoding":   {"gzip, deflate, br, zstd"},
		"Content-Type":      {"application/json"},
		"User-Agent":        {"claude-cli/2.1.280 (external, cli)"},
		"X-App":             {"cli"},
		"Anthropic-Beta":    {betaProfile},
		"Anthropic-Version": {"2023-06-01"},
		"Anthropic-Dangerous-Direct-Browser-Access": {"true"},
		"X-Claude-Code-Session-Id":                  {"11111111-2222-4333-8444-555555555555"},
		"X-Client-Request-Id":                       {"66666666-7777-4888-8999-aaaaaaaaaaaa"},
		"X-Stainless-Lang":                          {"js"},
		"X-Stainless-Runtime":                       {"node"},
		"X-Stainless-Package-Version":               {"0.112.1"},
		"X-Stainless-Runtime-Version":               {"v26.3.0"},
		"X-Stainless-OS":                            {"MacOS"},
		"X-Stainless-Arch":                          {"arm64"},
		"X-Stainless-Retry-Count":                   {"0"},
		"X-Stainless-Timeout":                       {"600"},
	}
}

func pikewayTitle280Payload() []byte {
	encoded, _ := json.Marshal(pikewayTestHelperUserID)
	return []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":80,"messages":[{"role":"user","content":"generate title"}],"metadata":{"user_id":` + string(encoded) + `},"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}}}}`)
}

func pikewayStructured258Payload() []byte {
	encoded, _ := json.Marshal(pikewayTestHelperUserID)
	return []byte(`{"model":"claude-haiku-4-5-20251001","messages":[{"role":"user","content":[{"type":"text","text":"helper probe"}]}],"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.258; cc_entrypoint=cli; cch=00000;"},{"type":"text","text":"You are Claude Code, Anthropic's official CLI for Claude."},{"type":"text","text":"Return a short title."}],"tools":[],"metadata":{"user_id":` + string(encoded) + `},"max_tokens":32000,"thinking":{"type":"disabled"},"temperature":1,"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"title":{"type":"string"}},"required":["title"],"additionalProperties":false}}},"stream":true}`)
}

func TestShouldDefaultOAuthCloak(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   ClaudeCloakPolicyInput
		want bool
	}{
		{
			name: "direct Messages OAuth on official Anthropic base defaults to cloak",
			in: ClaudeCloakPolicyInput{
				BaseURL: "https://api.anthropic.com", TokenType: "oauth",
				CallerUserAgent: "pi (linux; x64)", DirectMessages: true, CloakMode: "auto",
			},
			want: true,
		},
		{
			name: "translated OAuth on official base defaults to cloak",
			in:   ClaudeCloakPolicyInput{BaseURL: "https://api.anthropic.com", TokenType: "oauth", DirectMessages: false},
			want: true,
		},
		{
			name: "OAuth on custom gateway base defaults to cloak",
			in:   ClaudeCloakPolicyInput{BaseURL: "https://gateway.example.com", TokenType: "oauth", DirectMessages: true},
			want: true,
		},
		{
			name: "explicit cloak never disables default OAuth cloak",
			in:   ClaudeCloakPolicyInput{TokenType: "oauth", CloakMode: "never", DirectMessages: true},
			want: false,
		},
		{
			name: "confirmed native Claude Code never cloaked even in auto or always",
			in:   ClaudeCloakPolicyInput{TokenType: "oauth", ConfirmedClaudeCode: true, CloakMode: "always"},
			want: false,
		},
		{
			name: "API key without explicit cloak stays uncloaked in auto",
			in:   ClaudeCloakPolicyInput{TokenType: "api_key", DirectMessages: true, CloakMode: "auto"},
			want: false,
		},
		{
			name: "API key with explicit cloak configured cloaks in auto",
			in:   ClaudeCloakPolicyInput{TokenType: "api_key", CloakConfigured: true, CloakMode: "auto"},
			want: true,
		},
		{
			name: "API key with explicit CLI fingerprint profile cloaks in auto",
			in:   ClaudeCloakPolicyInput{TokenType: "api_key", ProfileClaudeCodeCLI: true},
			want: true,
		},
		{
			name: "cloak mode always cloaks unconfirmed API key",
			in:   ClaudeCloakPolicyInput{TokenType: "api_key", CloakMode: "always"},
			want: true,
		},
		{
			name: "case and whitespace tolerant cloak mode and token type",
			in:   ClaudeCloakPolicyInput{TokenType: " OAuth ", CloakMode: " Auto "},
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldDefaultOAuthCloak(tc.in); got != tc.want {
				t.Fatalf("ShouldDefaultOAuthCloak() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsClaudeCloakTitle280HelperBody(t *testing.T) {
	t.Parallel()

	if !IsClaudeCloakTitle280HelperBody(pikewayTitle280Payload()) {
		t.Fatal("valid 2.1.280 title helper payload not recognized")
	}
	invalid := []string{
		`{"model":"claude-haiku-4-5-20251001","max_tokens":81,"messages":[{"role":"user","content":"generate title"}],"metadata":{"user_id":"u"},"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}}}}`,
		`{"model":"claude-haiku-4-5-20251001","max_tokens":80,"messages":[{"role":"user","content":[{"type":"text","text":"generate title"}]}],"metadata":{"user_id":"u"},"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}}}}`,
		`{"model":"claude-haiku-4-5-20251001","max_tokens":80,"messages":[{"role":"user","content":"t"}],"metadata":{"user_id":"u"},"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}}},"stream":false}`,
		`{"model":"claude-haiku-4-5-20251001","max_tokens":80,"messages":[{"role":"user","content":"t"}],"metadata":{"user_id":"u"},"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{}}}}}`,
		`{"model":"claude-haiku-4-5-20251001","max_tokens":80,"messages":[{"role":"user","content":"t"}],"metadata":{"user_id":"u"},"output_config":{"format":{"type":"json_object","schema":{"type":"object"}}}}`,
		// Wrong key order: max_tokens before model breaks exact key-order contract.
		`{"max_tokens":80,"model":"claude-haiku-4-5-20251001","messages":[{"role":"user","content":"t"}],"metadata":{"user_id":"u"},"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}}}}`,
	}
	for i, raw := range invalid {
		if IsClaudeCloakTitle280HelperBody([]byte(raw)) {
			t.Fatalf("case %d unexpectedly accepted: %s", i, raw)
		}
	}
}

func TestIsClaudeCloakMeasuredHelperRequest(t *testing.T) {
	t.Parallel()

	titleBeta := pikewayTitle280Beta()
	titleBody := pikewayTitle280Payload()
	legacyBeta := pikewayClaudeCloakHelperBetaProfile(true, "structured-outputs-2025-12-15")
	structuredBody := pikewayStructured258Payload()

	if !IsClaudeCloakMeasuredHelperRequest(pikewayHelperHeaders(titleBeta), titleBody, false) {
		t.Fatal("2.1.280 beta + 2.1.280 body should match measured helper")
	}
	// Cross-mismatch rejection (exact 4332048dda regression pair).
	if IsClaudeCloakMeasuredHelperRequest(pikewayHelperHeaders(titleBeta), structuredBody, false) {
		t.Fatal("2.1.280 beta with 2.1.258 structured body must be rejected")
	}
	if IsClaudeCloakMeasuredHelperRequest(pikewayHelperHeaders(legacyBeta), titleBody, false) {
		t.Fatal("legacy structured beta with 2.1.280 title body must be rejected")
	}
	// Structured positive control still matches.
	if !IsClaudeCloakMeasuredHelperRequest(pikewayHelperHeaders(legacyBeta), structuredBody, false) {
		t.Fatal("legacy structured beta + body should still match")
	}
	// count_tokens never matches helper profile.
	if IsClaudeCloakMeasuredHelperRequest(pikewayHelperHeaders(titleBeta), titleBody, true) {
		t.Fatal("count_tokens must not match helper")
	}
	// Session mismatch rejects.
	badSess := pikewayHelperHeaders(titleBeta)
	badSess.Set("X-Claude-Code-Session-Id", "22222222-2222-4333-8444-555555555555")
	if IsClaudeCloakMeasuredHelperRequest(badSess, titleBody, false) {
		t.Fatal("session mismatch must reject helper")
	}
	// claude-code beta present rejects markerless helper profile.
	withCCBeta := pikewayHelperHeaders(titleBeta)
	withCCBeta.Set("Anthropic-Beta", titleBeta+",claude-code-20250219")
	if IsClaudeCloakMeasuredHelperRequest(withCCBeta, titleBody, false) {
		t.Fatal("beta containing claude-code-20250219 must reject markerless helper profile")
	}
}
