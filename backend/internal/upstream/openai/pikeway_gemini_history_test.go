package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_gemini_history_test.go verifies imported tool history and exact destination isolation.

func TestPikewayGeminiImportedHistory(t *testing.T) {
	body := []byte(`{"model":"gemini-test","messages":[{"role":"assistant","tool_calls":[{"id":"call_a__thought__foreign","type":"function","function":{"name":"x","arguments":"{}"}},{"id":"call_b","type":"function","extra_content":{"google":{"thought_signature":"real"}}},{"id":"call_c","type":"function","extra_content":{"google":{"thought_signature":""}}},{"id":"custom","type":"custom"}]},{"role":"tool","tool_call_id":"call_a__thought__foreign","content":"result"}]}`)
	out := pikewayGeminiChatHistory("https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", body)
	require.Equal(t, "skip_thought_signature_validator", gjson.GetBytes(out, "messages.0.tool_calls.0.extra_content.google.thought_signature").String())
	require.Equal(t, "real", gjson.GetBytes(out, "messages.0.tool_calls.1.extra_content.google.thought_signature").String())
	require.Empty(t, gjson.GetBytes(out, "messages.0.tool_calls.2.extra_content.google.thought_signature").String())
	require.False(t, gjson.GetBytes(out, "messages.0.tool_calls.3.extra_content").Exists())
	require.Equal(t, "call_a__thought__foreign", gjson.GetBytes(out, "messages.1.tool_call_id").String())
	require.Equal(t, out, pikewayGeminiChatHistory("https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", out))
	require.False(t, gjson.GetBytes(body, "messages.0.tool_calls.0.extra_content").Exists())
}

func TestPikewayGeminiHistoryDestination(t *testing.T) {
	body := []byte(`{"messages":[{"role":"assistant","tool_calls":[{"type":"function"}]}]}`)
	for _, destination := range []string{
		"https://example.com/v1beta/openai/chat/completions",
		"https://generativelanguage.googleapis.com.example.com/v1beta/openai/chat/completions",
		"http://generativelanguage.googleapis.com/v1beta/openai/chat/completions",
		"https://generativelanguage.googleapis.com:444/v1beta/openai/chat/completions",
		"https://user@generativelanguage.googleapis.com/v1beta/openai/chat/completions",
		"https://generativelanguage.googleapis.com/v1beta/models/gemini:generateContent",
	} {
		require.Equal(t, body, pikewayGeminiChatHistory(destination, body), destination)
	}
}
