package openai

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRejectedFieldRetryBody removes optional fields the upstream names in a
// 400 and leaves the request alone when removal would change paid caching.
func TestRejectedFieldRetryBody(t *testing.T) {
	const breakpoint = `"prompt_cache_breakpoint":{"mode":"explicit"}`
	for name, tt := range map[string]struct{ body, response, want string }{
		"tool calls": {
			`{"model":"m","max_tool_calls":3}`,
			`{"detail":"Unsupported parameter: max_tool_calls"}`, `{"model":"m"}`,
		},
		"content part": {
			`{"input":[{"role":"user","content":[{"type":"input_text","text":"a",` + breakpoint + `}]},{"role":"user",` + breakpoint + `,"content":"b"}]}`,
			`{"error":{"code":"unknown_parameter","param":"input[0].content[0].prompt_cache_breakpoint","message":"Unknown parameter: 'input[0].content[0].prompt_cache_breakpoint'."}}`,
			`{"input":[{"role":"user","content":[{"type":"input_text","text":"a"}]},{"role":"user","content":"b"}]}`,
		},
		"tool result part": {
			`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"a",` + breakpoint + `}]}]}`,
			`{"error":{"code":"unknown_parameter","param":"input[0].output[0].prompt_cache_breakpoint","message":"Unknown parameter: 'input[0].output[0].prompt_cache_breakpoint'."}}`,
			`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"a"}]}]}`,
		},
		"paid retention": {
			`{"input":[{"role":"user","content":[{"type":"input_text","text":"a","prompt_cache_breakpoint":{"mode":"explicit","ttl":"24h"}}]}]}`,
			`{"error":{"code":"unknown_parameter","param":"input[0].content[0].prompt_cache_breakpoint","message":"Unknown parameter: 'input[0].content[0].prompt_cache_breakpoint'."}}`, "",
		},
		"other error": {`{"max_tool_calls":3}`, `{"error":{"code":"invalid_value","message":"max_tool_calls is too small"}}`, ""},
	} {
		out, _, changed, err := NormalizeOpenAIResponsesRejectedFieldRetryBody(http.StatusBadRequest, []byte(tt.body), []byte(tt.response))
		require.NoError(t, err, name)
		require.Equal(t, tt.want != "", changed, name)
		if tt.want != "" {
			require.JSONEq(t, tt.want, string(out), name)
		}
	}
}
