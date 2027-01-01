package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// pikeway_cloak_billing_test.go proves existing billing alignment coverage, post-UA gap fixes, and first-user fingerprint invariance.

func TestPikewayClaudeCloakAlignBillingVersionLocalCoverageAndGaps(t *testing.T) {
	const userMsg = "这是一个用于验证中文指纹计算的测试消息，请保持一致。"
	fpTarget := ComputeClaudeCodeFingerprint([]byte(`{"messages":[{"role":"user","content":"`+userMsg+`"}]}`), "2.1.283")

	t.Run("array system basic alignment matches existing SyncBillingHeaderVersion", func(t *testing.T) {
		body := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81.df2; cc_entrypoint=cli;"},{"type":"text","text":"Keep"}],"messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		existing := SyncBillingHeaderVersion(body, "claude-cli/2.1.283 (external, cli)")
		aligned := AlignClaudeBillingVersionWithUA(body, "claude-cli/2.1.283 (external, cli)")
		require.Equal(t, string(existing), string(aligned))
		require.Equal(t, string(aligned), string(AlignClaudeBillingVersionWithUA(aligned, "claude-cli/2.1.283 (external, cli)")))
	})

	t.Run("plain marker stays plain and string-form system is supported", func(t *testing.T) {
		arrayBody := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		require.Equal(t, `x-anthropic-billing-header: cc_version=2.1.283; cc_entrypoint=cli;`,
			gjson.GetBytes(AlignClaudeBillingVersionWithUA(arrayBody, "claude-cli/2.1.283"), "system.0.text").String())

		strBody := []byte(`{"system":"x-anthropic-billing-header: cc_version=2.1.81.000; cc_entrypoint=cli;","messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		require.Equal(t, strBody, SyncBillingHeaderVersion(strBody, "claude-cli/2.1.283"), "existing rewriteBillingHeaderBlocks skips string-form system")
		fixed := AlignClaudeBillingVersionWithUA(strBody, "claude-cli/2.1.283")
		require.Equal(t, `x-anthropic-billing-header: cc_version=2.1.283.`+fpTarget+`; cc_entrypoint=cli;`, gjson.GetBytes(fixed, "system").String())
		require.Equal(t, gjson.GetBytes(strBody, "messages").Raw, gjson.GetBytes(fixed, "messages").Raw)
	})

	t.Run("stale fingerprint with matching version and oversized hex suffix fixed", func(t *testing.T) {
		stale := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.283.000; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		require.Contains(t, gjson.GetBytes(AlignClaudeBillingVersionWithUA(stale, "claude-cli/2.1.283"), "system.0.text").String(), "cc_version=2.1.283."+fpTarget+";")

		fourHex := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81.abcd; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		existingFour := gjson.GetBytes(SyncBillingHeaderVersion(fourHex, "claude-cli/2.1.283"), "system.0.text").String()
		require.Contains(t, existingFour, ".abcd", "existing regex leaves 4-char suffix tail behind")
		fixedFour := gjson.GetBytes(AlignClaudeBillingVersionWithUA(fourHex, "claude-cli/2.1.283"), "system.0.text").String()
		require.Equal(t, "x-anthropic-billing-header: cc_version=2.1.283."+fpTarget+"; cc_entrypoint=cli;", fixedFour)
	})

	t.Run("lookalike keys and non-CLI UA untouched", func(t *testing.T) {
		body := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: foo_cc_version=2.1.81.000; cc_entrypoint=cli;"}],"messages":[]}`)
		require.Equal(t, string(body), string(AlignClaudeBillingVersionWithUA(body, "claude-cli/2.1.283")))
		normal := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81;"}],"messages":[]}`)
		require.Equal(t, string(normal), string(AlignClaudeBillingVersionWithUA(normal, "Mozilla/5.0")))
		require.Equal(t, string(normal), string(AlignClaudeBillingVersionWithUA(normal, "")))
	})

	t.Run("apikey provider UA override gap closed end-to-end", func(t *testing.T) {
		body := []byte(`{"model":"claude-sonnet-4-6","max_tokens":32,"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81.000; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		options := RequestOptions{
			URL:            func() (string, error) { return "https://gateway.example.com/v1/messages", nil },
			FastMode:       func(_ context.Context, b []byte, h http.Header) ([]byte, http.Header, error) { return b, h, nil },
			FilterSet:      func(context.Context) map[string]struct{} { return nil },
			BetaOverride:   func() (string, bool) { return "", false },
			ApplyOverrides: func(h http.Header) { SetHeaderRaw(h, "User-Agent", "claude-cli/2.1.283 (external, cli)") },
		}
		req, wireBody, err := BuildRequest(t.Context(), body, "tok", "apikey", "claude-sonnet-4-6", false, false, options)
		require.NoError(t, err)
		finalUA := GetHeaderRaw(req.Header, "User-Agent")
		require.Equal(t, "claude-cli/2.1.283 (external, cli)", finalUA)
		// Post-override AlignClaudeBillingVersionWithUA closes the apikey UA override gap on the wire.
		expectedFP := ComputeClaudeCodeFingerprint(wireBody, "2.1.283")
		require.Contains(t, gjson.GetBytes(wireBody, "system.0.text").String(), "cc_version=2.1.283."+expectedFP+";")
		require.Equal(t, string(wireBody), string(AlignClaudeBillingVersionWithUA(wireBody, finalUA)))
	})

	t.Run("oauth forwarding-disabled and mimic paths already aligned by pikewayFinalizeRequestVersion", func(t *testing.T) {
		body := []byte(`{"model":"claude-sonnet-4-6","max_tokens":32,"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.330.abc; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		for _, mimic := range []bool{false, true} {
			options := RequestOptions{
				OAuth:          true,
				ClientHeaders:  http.Header{"User-Agent": {"claude-cli/2.1.250 (external, cli)"}},
				Forwarding:     func(context.Context) (bool, bool) { return false, false },
				URL:            func() (string, error) { return "https://api.anthropic.com/v1/messages", nil },
				FastMode:       func(_ context.Context, b []byte, h http.Header) ([]byte, http.Header, error) { return b, h, nil },
				FilterSet:      func(context.Context) map[string]struct{} { return nil },
				BetaOverride:   func() (string, bool) { return "", false },
				ApplyOverrides: func(http.Header) {},
			}
			req, wireBody, err := BuildRequest(t.Context(), body, "tok", "oauth", "claude-sonnet-4-6", false, mimic, options)
			require.NoError(t, err)
			finalUA := GetHeaderRaw(req.Header, "User-Agent")
			require.Contains(t, gjson.GetBytes(wireBody, "system.0.text").String(), "cc_version="+clientmeta.ExtractClaudeCLIVersion(finalUA)+".",
				"pikewayFinalizeRequestVersion already aligns OAuth array billing markers after overrides")
			require.Equal(t, string(wireBody), string(AlignClaudeBillingVersionWithUA(wireBody, finalUA)))
		}
	})

	t.Run("oauth string-form system aligned after final UA overrides", func(t *testing.T) {
		body := []byte(`{"model":"claude-sonnet-4-6","max_tokens":32,"system":"x-anthropic-billing-header: cc_version=2.1.330.abc; cc_entrypoint=cli;","messages":[{"role":"user","content":"` + userMsg + `"}]}`)
		options := RequestOptions{
			OAuth:          true,
			ClientHeaders:  http.Header{"User-Agent": {"claude-cli/2.1.250 (external, cli)"}},
			Forwarding:     func(context.Context) (bool, bool) { return false, false },
			URL:            func() (string, error) { return "https://api.anthropic.com/v1/messages", nil },
			FastMode:       func(_ context.Context, b []byte, h http.Header) ([]byte, http.Header, error) { return b, h, nil },
			FilterSet:      func(context.Context) map[string]struct{} { return nil },
			BetaOverride:   func() (string, bool) { return "", false },
			ApplyOverrides: func(http.Header) {},
		}
		req, wireBody, err := BuildRequest(t.Context(), body, "tok", "oauth", "claude-sonnet-4-6", false, false, options)
		require.NoError(t, err)
		finalUA := GetHeaderRaw(req.Header, "User-Agent")
		require.Contains(t, gjson.GetBytes(wireBody, "system").String(), "cc_version="+clientmeta.ExtractClaudeCLIVersion(finalUA)+".",
			"post-override AlignClaudeBillingVersionWithUA aligns string-form system on the wire")
		require.Equal(t, string(wireBody), string(AlignClaudeBillingVersionWithUA(wireBody, finalUA)))
	})
}

func TestPikewayClaudeCloakBillingFingerprintFirstUserEvidence(t *testing.T) {
	vectors := []struct {
		name string
		text string
		want string
	}{
		{"empty", "", "49b"},
		{"short_ascii", "hi", "49b"},
		{"ascii", "abcdefghijklmnopqrstuvwxyz", "2e9"},
		{"chinese", "这是一个用于验证中文指纹计算的测试消息，请保持一致。", "c7e"},
		{"mixed", "abcd中fg文ijklmnopqrst界", "183"},
		{"emoji_before_indices", "😀abcdefghijklmnopqrstuvwxyz", "c16"},
		{"isolated_high", "abcd😀fghijklmnopqrstuvwxyz", "d96"},
		{"sampled_pair", "abcd😀😀efghijklmnopqrstuvwxyz", "0e9"},
		{"nul", "abcd\x00fg\x00hijklmnopqrs\x00", "03e"},
	}
	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			for _, version := range []string{"2.1.283", "2.1.346"} {
				for _, arrayForm := range []bool{false, true} {
					var content any = tc.text
					if arrayForm {
						content = []map[string]string{{"type": "text", "text": tc.text}}
					}
					messagesTurn1 := []map[string]any{
						{"role": "assistant", "content": "assistant preface before first user"},
						{"role": "user", "content": content},
					}
					body1, err := json.Marshal(map[string]any{"messages": messagesTurn1})
					require.NoError(t, err)
					messagesTurn2 := append(append([]map[string]any{}, messagesTurn1...),
						map[string]any{"role": "assistant", "content": "reply changes"},
						map[string]any{"role": "user", "content": "different second-turn user text ZZZ"},
					)
					body2, err := json.Marshal(map[string]any{"messages": messagesTurn2})
					require.NoError(t, err)
					messagesTurn3 := append(append([]map[string]any{}, messagesTurn2...),
						map[string]any{"role": "assistant", "content": "another reply"},
						map[string]any{"role": "user", "content": "third turn completely unrelated 99999"},
					)
					body3, err := json.Marshal(map[string]any{"messages": messagesTurn3})
					require.NoError(t, err)

					fp1 := ComputeClaudeCodeFingerprint(body1, version)
					fp2 := ComputeClaudeCodeFingerprint(body2, version)
					fp3 := ComputeClaudeCodeFingerprint(body3, version)
					require.Equal(t, fp1, fp2, "local fingerprint changes across turns")
					require.Equal(t, fp1, fp3, "local fingerprint changes at turn 3")
					require.Equal(t, ComputeClaudeBillingTextFingerprint(ExtractFirstUserText(body1), version), fp1)
					require.Equal(t, ComputeClaudeBillingTextFingerprint(ClaudeCloakFirstUserMessageText(body1), version), fp1)
					require.Equal(t, ComputeClaudeBillingTextFingerprint(tc.text, version), fp1)
					if version == "2.1.283" {
						require.Equal(t, tc.want, fp1)
					}
				}
			}
		})
	}
}

func TestPikewayClaudeCloakBillingFingerprintReminderTextBoundary(t *testing.T) {
	// ExtractFirstUserText skips leading currentDate/context reminder blocks just like source claudeBillingFingerprintMessageText.
	dateReminder := claudeCloakDateReminderTextPrefix + "2027-01-01</system-reminder>"
	reminderFirst, err := json.Marshal(map[string]any{
		"system": []map[string]string{{"type": "text", "text": "x-anthropic-billing-header: cc_version=2.1.283.000; cc_entrypoint=cli;"}},
		"messages": []map[string]any{
			{"role": "user", "content": []map[string]string{{"type": "text", "text": dateReminder}, {"type": "text", "text": "actual question"}}},
			{"role": "assistant", "content": "a"},
			{"role": "user", "content": "later turn"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "actual question", ExtractFirstUserText(reminderFirst))
	require.Equal(t, ClaudeCloakFirstUserMessageText(reminderFirst), ExtractFirstUserText(reminderFirst))
	require.Equal(t,
		ComputeClaudeBillingTextFingerprint("actual question", "2.1.283"),
		ComputeClaudeCodeFingerprint(reminderFirst, "2.1.283"),
	)
	require.NotEqual(t,
		ComputeClaudeBillingTextFingerprint(dateReminder, "2.1.283"),
		ComputeClaudeCodeFingerprint(reminderFirst, "2.1.283"),
	)

	// Ordinary single-block and string-content bodies have identical local and source text selection.
	plain := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"hello 世界"}]},{"role":"assistant","content":"ok"},{"role":"user","content":"turn 2"}]}`)
	require.Equal(t, ExtractFirstUserText(plain), ClaudeCloakFirstUserMessageText(plain))
	require.Equal(t, ComputeClaudeCodeFingerprint(plain, "2.1.283"), ComputeClaudeBillingTextFingerprint(ClaudeCloakFirstUserMessageText(plain), "2.1.283"))
}
