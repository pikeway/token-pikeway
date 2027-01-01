package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// TestMessageToolsReachUpstream converts a Kimi conversation that declares and
// then replaces a tool in system messages.
func TestMessageToolsReachUpstream(t *testing.T) {
	encode := func(upstream protocol.ProtocolID, messages string) (string, error) {
		x, err := NewExchange([]byte(`{"model":"m","tools":[{"type":"function","function":{"name":"read"}}],"messages":[`+messages+`]}`), Options{Route: Route{
			Client: protocol.ProtocolOpenAIChatCompletions, Upstream: upstream,
		}})
		require.NoError(t, err)
		out, err := x.UpstreamRequest()
		return string(out), err
	}
	const conversation = `{"role":"user","content":"hi"},
		{"role":"system","tools":[{"type":"function","function":{"name":"find","description":"old"}}]},
		{"role":"assistant","content":"ok"},
		{"role":"system","tools":[{"type":"function","function":{"name":"find","description":"new"}}]},
		{"role":"user","content":"go"}`
	for _, upstream := range []protocol.ProtocolID{protocol.ProtocolOpenAIResponses, protocol.ProtocolAnthropicMessages} {
		out, err := encode(upstream, conversation)
		require.NoError(t, err)
		require.Equal(t, `["read","find"]`, gjson.Get(out, "tools.#.name").Raw)
		require.Equal(t, "new", gjson.Get(out, "tools.1.description").String())
		list := gjson.Get(out, "input.#.role")
		if upstream == protocol.ProtocolAnthropicMessages {
			list = gjson.Get(out, "messages.#.role")
		}
		require.Equal(t, `["user","assistant","user"]`, list.Raw)
	}
	out, err := encode(protocol.ProtocolOpenAIChatCompletions, conversation)
	require.NoError(t, err)
	require.Equal(t, "find", gjson.Get(out, "messages.1.tools.0.function.name").String())

	_, err = encode(protocol.ProtocolOpenAIResponses, `{"role":"system","tools":[{"type":"function","function":{}}]}`)
	require.ErrorContains(t, err, "messages[0].tools[0]")
}

// TestToolChangesReachUpstream converts a Claude conversation that adds, replaces,
// surfaces and withdraws tools in system messages.
func TestToolChangesReachUpstream(t *testing.T) {
	const body = `{"model":"m","max_tokens":10,"tools":[
		{"name":"read","input_schema":{"type":"object"}},
		{"name":"old","input_schema":{"type":"object"}},
		{"name":"again","input_schema":{"type":"object"}}],"messages":[
		{"role":"user","content":"hi"},
		{"role":"system","content":[
			{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"query","description":"v1","input_schema":{"type":"object"}}}},
			{"type":"tool_removal","tool":{"type":"tool_reference","name":"old"}},
			{"type":"tool_removal","tool":{"type":"tool_reference","name":"again"}}]},
		{"role":"assistant","content":"ok"},
		{"role":"user","content":"go"},
		{"role":"system","content":[
			{"type":"text","text":"Query changed."},
			{"type":"tool_addition","tool":{"type":"tool_reference","name":"again"}},
			{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"query","description":"v2","input_schema":{"type":"object","properties":{"sql":{"type":"string"}}}}}}]}]}`
	convertTo := func(body string, upstream protocol.ProtocolID) (string, error) {
		x, err := NewExchange([]byte(body), Options{Route: Route{Client: protocol.ProtocolAnthropicMessages, Upstream: upstream}})
		require.NoError(t, err)
		out, err := x.UpstreamRequest()
		return string(out), err
	}
	for upstream, prefix := range map[protocol.ProtocolID]string{
		protocol.ProtocolOpenAIResponses:       "tools.#.",
		protocol.ProtocolOpenAIChatCompletions: "tools.#.function.",
		protocol.ProtocolGeminiGenerateContent: "tools.0.functionDeclarations.#.",
	} {
		out, err := convertTo(body, upstream)
		require.NoError(t, err)
		require.JSONEq(t, `["read","query","again"]`, gjson.Get(out, prefix+"name").Raw, upstream)
		require.Contains(t, gjson.Get(out, prefix+"description").Raw, "v2")
		require.Contains(t, out, "Query changed.")
		require.NotContains(t, out, "tool_addition")
	}

	_, err := convertTo(`{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"hi"},
		{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":""}}}]}]}`, protocol.ProtocolOpenAIResponses)
	require.ErrorContains(t, err, "messages[1].content[0]")
}
