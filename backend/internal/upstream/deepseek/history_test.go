package deepseek

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestFillMissingThinking repairs only tool turns without thinking, and only
// while thinking is on.
func TestFillMissingThinking(t *testing.T) {
	history := `"messages":[{"role":"user","content":"hi"},
		{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"run","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"ok"}]},
		{"role":"assistant","content":[{"type":"thinking","thinking":"x"},{"type":"tool_use","id":"b","name":"run","input":{}}]},
		{"role":"assistant","content":[{"type":"text","text":"done"}]}]}`
	out := FillMissingThinking([]byte("{" + history))
	require.Equal(t, `["thinking","tool_use"]`, gjson.GetBytes(out, "messages.1.content.#.type").Raw)
	require.Equal(t, " ", gjson.GetBytes(out, "messages.1.content.0.thinking").String())
	require.Equal(t, `["thinking","tool_use"]`, gjson.GetBytes(out, "messages.3.content.#.type").Raw)
	require.Equal(t, `["text"]`, gjson.GetBytes(out, "messages.4.content.#.type").Raw)

	for _, off := range []string{`"thinking":{"type":"disabled"}`, `"output_config":{"effort":"none"}`} {
		body := []byte("{" + off + "," + history)
		require.Equal(t, string(body), string(FillMissingThinking(body)))
	}
}

// TestLiftToolOutputImages keeps parallel outputs together with a notice
// between them, and leaves a body without output images alone.
func TestLiftToolOutputImages(t *testing.T) {
	out := LiftToolOutputImages([]byte(`{"input":[
		{"type":"function_call","call_id":"a","name":"see","arguments":"{}"},
		{"type":"function_call","call_id":"b","name":"see","arguments":"{}"},
		{"type":"function_call_output","call_id":"a","output":[{"type":"input_text","text":"one"},{"type":"input_image","image_url":"data:image/png;base64,AA=="}]},
		{"type":"message","role":"developer","content":"notice"},
		{"type":"function_call_output","call_id":"b","output":"two"},
		{"type":"message","role":"user","content":"next"}]}`))
	input := gjson.GetBytes(out, "input")
	require.Equal(t, `["function_call","function_call","function_call_output","function_call_output","message","message","message"]`, input.Get("#.type").Raw)
	require.Contains(t, input.Get("2.output").String(), "one\n[Tool output media")
	require.Equal(t, "two", input.Get("3.output").String())
	require.Equal(t, "user", input.Get("4.role").String())
	require.Contains(t, input.Get("4.content.0.text").String(), "call a")
	require.Equal(t, "input_image", input.Get("4.content.1.type").String())
	require.Equal(t, "developer", input.Get("5.role").String())
	require.Equal(t, "next", input.Get("6.content").String())

	plain := []byte(`{"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"x"}]},{"type":"function_call_output","call_id":"a","output":"t"}]}`)
	require.Equal(t, string(plain), string(LiftToolOutputImages(plain)))
}

// TestIsOfficialURL accepts only DeepSeek's own host.
func TestIsOfficialURL(t *testing.T) {
	require.True(t, IsOfficialURL("https://api.deepseek.com/anthropic"))
	require.False(t, IsOfficialURL("https://api.deepseek.com.example.org"))
	require.False(t, IsOfficialURL(""))
}
