package convert

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// TestLateSystemMessageKeepsPromptPrefix adds a developer message to a running
// conversation and expects the top-level system and earlier messages to stay the
// same, also when the message sits between a tool call and its result.
func TestLateSystemMessageKeepsPromptPrefix(t *testing.T) {
	encode := func(items ...string) string {
		x, err := NewExchange([]byte(`{"model":"m","input":[`+strings.Join(items, ",")+`]}`),
			Options{Route: Route{Client: protocol.ProtocolOpenAIResponses, Upstream: protocol.ProtocolAnthropicMessages}})
		require.NoError(t, err)
		out, err := x.UpstreamRequest()
		require.NoError(t, err)
		return string(out)
	}
	lead := []string{
		`{"type":"message","role":"developer","content":"base rules"}`,
		`{"type":"message","role":"user","content":"hi"}`,
		`{"type":"function_call","call_id":"c1","name":"run","arguments":"{}"}`,
	}
	result := `{"type":"function_call_output","call_id":"c1","output":"ok"}`
	late := `{"type":"message","role":"developer","content":"new rule"}`

	before := encode(append(lead[:3:3], result)...)
	for name, tail := range map[string][]string{"after result": {result, late}, "before result": {late, result}} {
		t.Run(name, func(t *testing.T) {
			after := encode(append(lead[:3:3], tail...)...)
			require.Equal(t, "base rules", gjson.Get(before, "system.0.text").String(), before)
			require.Equal(t, gjson.Get(before, "system").Raw, gjson.Get(after, "system").Raw)
			require.Equal(t, gjson.Get(before, "messages.1").Raw, gjson.Get(after, "messages.1").Raw)
			last := gjson.Get(after, "messages.2")
			require.Equal(t, "user", last.Get("role").String(), after)
			require.Equal(t, "tool_result", last.Get("content.0.type").String(), after)
			require.Equal(t, "<system-reminder>\nnew rule\n</system-reminder>", last.Get("content.1.text").String(), after)
		})
	}
}
