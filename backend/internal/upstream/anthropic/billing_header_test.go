package anthropic

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestSyncBillingHeaderVersion covers fingerprinted markers, plain markers,
// absent system content, and unusable User-Agent values. Matching inputs update
// version text, while identity cases keep the supplied body bytes.
func TestSyncBillingHeaderVersion(t *testing.T) {
	tests := []struct {
		name      string // case display name
		body      string // request JSON input
		userAgent string // candidate User-Agent value
		wantSub   string // expected marker substring
		unchanged bool   // expected identity outcome
	}{
		{
			name:      "replaces cc_version and recomputes message-derived suffix",
			body:      `{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81.df2; cc_entrypoint=cli; cch=00000;"},{"type":"text","text":"You are Claude Code.","cache_control":{"type":"ephemeral"}}],"messages":[]}`,
			userAgent: "claude-cli/2.1.22 (external, cli)",
			wantSub:   "cc_version=2.1.22." + ComputeClaudeCodeFingerprint([]byte(`{"messages":[]}`), "2.1.22"),
		},
		{
			name:      "no billing header in system",
			body:      `{"system":[{"type":"text","text":"You are Claude Code."}],"messages":[]}`,
			userAgent: "claude-cli/2.1.22",
			unchanged: true,
		},
		{
			name:      "no system field",
			body:      `{"messages":[]}`,
			userAgent: "claude-cli/2.1.22",
			unchanged: true,
		},
		{
			name:      "user-agent without version",
			body:      `{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81; cc_entrypoint=cli; cch=00000;"}],"messages":[]}`,
			userAgent: "Mozilla/5.0",
			unchanged: true,
		},
		{
			name:      "empty user-agent",
			body:      `{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81; cc_entrypoint=cli; cch=00000;"}],"messages":[]}`,
			userAgent: "",
			unchanged: true,
		},
		{
			name:      "version already matches",
			body:      `{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.22; cc_entrypoint=cli; cch=00000;"}],"messages":[]}`,
			userAgent: "claude-cli/2.1.22",
			unchanged: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SyncBillingHeaderVersion([]byte(tt.body), tt.userAgent)
			if tt.unchanged {
				assert.Equal(t, tt.body, string(result), "body should remain unchanged")
			} else {
				assert.Contains(t, string(result), tt.wantSub)
				assert.NotContains(t, string(result), "cc_version=2.1.81")
			}
		})
	}
}

// TestSyncBillingHeaderVersion_RecomputesSuffixAndIsIdempotent updates a
// fingerprinted system marker for a fixed user message. The suffix matches the
// selected version, user messages remain equal, and repeating synchronization
// returns the same body.
func TestSyncBillingHeaderVersion_RecomputesSuffixAndIsIdempotent(t *testing.T) {
	body := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81.df2; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"hello world"}]}`)
	version := "2.1.22"
	result := SyncBillingHeaderVersion(body, "claude-cli/"+version)
	require.Contains(t, gjson.GetBytes(result, "system.0.text").String(),
		"cc_version="+version+"."+ComputeClaudeCodeFingerprint(body, version)+";")
	require.Equal(t, string(result), string(SyncBillingHeaderVersion(result, "claude-cli/"+version)))
	require.JSONEq(t, gjson.GetBytes(body, "messages").Raw, gjson.GetBytes(result, "messages").Raw)
}

func TestSyncOAuthBillingHeaderThirdPartyEntrypoints(t *testing.T) {
	const body = `{"model":"claude-sonnet-4-5","system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.330.abc; cc_entrypoint=claude-desktop-3p; cch=00000;"},{"type":"text","text":"Keep claude-desktop-3p in prompt"}],"messages":[{"role":"user","content":"hello"}]}`
	desktop3pUA := "claude-cli/2.1.330 (external, claude-desktop-3p, agent-sdk/0.3.330)"

	t.Run("oauth fingerprint keeps version and rewrites entrypoint", func(t *testing.T) {
		out := syncOAuthBillingHeader([]byte(body), "oauth", false, &Fingerprint{UserAgent: "claude-cli/2.9.0 (external, cli)"}, desktop3pUA)
		text := gjson.GetBytes(out, "system.0.text").String()
		version := "2.9.0"
		require.Contains(t, text, "cc_version="+version+"."+ComputeClaudeCodeFingerprint(out, version)+";")
		require.Contains(t, text, "cc_entrypoint=cli;")
		require.NotContains(t, text, "claude-desktop-3p")
		require.Equal(t, "Keep claude-desktop-3p in prompt", gjson.GetBytes(out, "system.1.text").String())
	})

	t.Run("oauth without fingerprint entrypoint preserves version", func(t *testing.T) {
		out := syncOAuthBillingHeader([]byte(body), "oauth", false, nil, desktop3pUA)
		text := gjson.GetBytes(out, "system.0.text").String()
		require.Contains(t, text, "cc_version=2.1.330.abc;")
		require.Contains(t, text, "cc_entrypoint=cli;")
	})

	t.Run("oauth malformed marked client UA syncs fallback version", func(t *testing.T) {
		out := syncOAuthBillingHeader([]byte(body), "oauth", false, nil, "claude-cli/2.9.0-local (external, claude-desktop-3p)")
		text := gjson.GetBytes(out, "system.0.text").String()
		version := CLIVersion()
		require.Contains(t, text, "cc_version="+version+"."+ComputeClaudeCodeFingerprint(out, version)+";")
		require.Contains(t, text, "cc_entrypoint=cli;")
	})

	t.Run("oauth first party vscode entrypoint unchanged", func(t *testing.T) {
		vscodeBody := `{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.330; cc_entrypoint=claude-vscode;"}]}`
		out := syncOAuthBillingHeader([]byte(vscodeBody), "oauth", false, nil, "claude-cli/2.1.330 (external, claude-vscode)")
		require.Contains(t, gjson.GetBytes(out, "system.0.text").String(), "cc_entrypoint=claude-vscode;")
	})

	t.Run("apikey preserves third party entrypoint", func(t *testing.T) {
		out := syncOAuthBillingHeader([]byte(body), "apikey", false, nil, desktop3pUA)
		require.Equal(t, body, string(out))
	})
}
