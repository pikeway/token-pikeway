package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_billing_unicode_test.go compares existing field checksums with independent Node.js vectors.

func TestPikewayBillingJavaScriptUnicode(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"empty", "", "49b"},
		{"short_ascii", "hi", "49b"},
		{"ascii", "abcdefghijklmnopqrstuvwxyz", "2e9"},
		{"chinese", "这是一个用于验证中文指纹计算的测试消息，请保持一致。", "c7e"},
		{"short_chinese", "你好世界呀", "4ed"},
		{"mixed", "abcd中fg文ijklmnopqrst界", "183"},
		{"emoji_before_indices", "😀abcdefghijklmnopqrstuvwxyz", "c16"},
		{"isolated_high", "abcd😀fghijklmnopqrstuvwxyz", "d96"},
		{"isolated_low", "abc😀efghijklmnopqrstuvwxyz", "d96"},
		{"sampled_pair", "abcd😀😀efghijklmnopqrstuvwxyz", "0e9"},
		{"nul", "abcd\x00fg\x00hijklmnopqrs\x00", "03e"},
	} {
		for _, blocks := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/string", true: "/blocks"}[blocks], func(t *testing.T) {
				var content any = tc.text
				if blocks {
					content = []map[string]string{{"type": "text", "text": tc.text}}
				}
				body, err := json.Marshal(map[string]any{"messages": []map[string]any{{"role": "user", "content": content}}})
				require.NoError(t, err)
				require.Equal(t, tc.want, ComputeClaudeCodeFingerprint(body, "2.1.283"))
				text, err := BuildBillingAttributionText(body, "2.1.283")
				require.NoError(t, err)
				require.Equal(t, "x-anthropic-billing-header: cc_version=2.1.283."+tc.want+"; cc_entrypoint=cli;", text)
			})
		}
	}
}

func TestPikewayBillingUnicodeSyncPreservesPayload(t *testing.T) {
	for _, initial := range []string{"2.1.81.df2", "2.1.283.000", "2.1.283.c7e"} {
		body := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=` + initial + `; cc_entrypoint=cli;"},{"type":"text","text":"Keep this prompt."}],"messages":[{"role":"user","content":"这是一个用于验证中文指纹计算的测试消息，请保持一致。"}],"unknown":{"keep":true}}`)
		updated := SyncBillingHeaderVersion(body, "claude-cli/2.1.283")
		require.Equal(t, "x-anthropic-billing-header: cc_version=2.1.283.c7e; cc_entrypoint=cli;", gjson.GetBytes(updated, "system.0.text").String())
		require.Equal(t, updated, SyncBillingHeaderVersion(updated, "claude-cli/2.1.283"))
		for _, path := range []string{"messages", "system.1", "unknown"} {
			require.Equal(t, gjson.GetBytes(body, path).Raw, gjson.GetBytes(updated, path).Raw)
		}
	}
}
