package convert

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

const searchTools = `"tools":[
	{"name":"Read","input_schema":{"type":"object"}},
	{"name":"ToolSearch","description":"find tools","input_schema":{"type":"object","properties":{"query":{"type":"string"}}}},
	{"name":"mcp__mail__send","description":"send mail","defer_loading":true,"input_schema":{"type":"object","properties":{"to":{"type":"string"}}}}]`

const searchHistory = `{"role":"user","content":"mail bob"},
	{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"ToolSearch","input":{"query":"mail"}}]},
	{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"tool_reference","tool_name":"mcp__mail__send"},{"type":"text","text":"1 match"}]},{"type":"text","text":"go"}]}`

// searchExchange builds a Messages request for a Codex target.
func searchExchange(t *testing.T, native bool, extra, messages string) *Exchange {
	t.Helper()
	x, err := NewExchange([]byte(`{"model":"claude","max_tokens":10,`+extra+searchTools+`,"messages":[`+messages+`]}`), Options{Route: Route{
		Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolOpenAIResponses,
		Dialect: ir.Dialect{Name: "openai", NativeToolSearch: native},
	}, Runtime: newDeterministicRuntime()})
	require.NoError(t, err)
	return x
}

// TestNativeToolSearchKeepsToolPrefix compares the declared tools before and
// after a search and checks the history items that carry the revealed tool.
func TestNativeToolSearchKeepsToolPrefix(t *testing.T) {
	encode := func(native bool, extra, messages string) string {
		out, err := searchExchange(t, native, extra, messages).UpstreamRequest()
		require.NoError(t, err)
		return string(out)
	}
	before := encode(true, "", `{"role":"user","content":"mail bob"}`)
	after := encode(true, "", searchHistory)
	require.Equal(t, gjson.Get(before, "tools").Raw, gjson.Get(after, "tools").Raw)
	require.Equal(t, `["function","tool_search"]`, gjson.Get(after, "tools.#.type").Raw)
	require.Equal(t, "client", gjson.Get(after, "tools.1.execution").String())
	require.Equal(t, "string", gjson.Get(after, "tools.1.parameters.properties.query.type").String())

	require.Equal(t, `["message","tool_search_call","tool_search_output","message"]`, gjson.Get(after, "input.#.type").Raw, after)
	require.Equal(t, "mail", gjson.Get(after, "input.1.arguments.query").String())
	require.Equal(t, gjson.Get(after, "input.1.call_id").String(), gjson.Get(after, "input.2.call_id").String())
	require.Equal(t, "mcp__mail__send", gjson.Get(after, "input.2.tools.0.name").String())
	require.True(t, gjson.Get(after, "input.2.tools.0.defer_loading").Bool())
	require.Equal(t, `["1 match","go"]`, gjson.Get(after, "input.3.content.#.text").Raw)

	for name, body := range map[string]string{
		"unknown model": encode(false, "", searchHistory),
		"forced search": encode(true, `"tool_choice":{"type":"tool","name":"ToolSearch"},`, searchHistory),
		"forced hidden": encode(true, `"tool_choice":{"type":"tool","name":"mcp__mail__send"},`, searchHistory),
	} {
		require.Equal(t, `["function","function","function"]`, gjson.Get(body, "tools.#.type").Raw, name)
	}
}

// TestNativeToolSearchCallReturnsToClient reads a native call in a stream and
// in a buffered answer. The client gets a ToolSearch tool_use in both.
func TestNativeToolSearchCallReturnsToClient(t *testing.T) {
	x := searchExchange(t, true, `"stream":true,`, searchHistory)
	_, err := x.UpstreamRequest()
	require.NoError(t, err)
	stream := x.Stream()
	var out strings.Builder
	for _, frame := range []sse.Frame{
		{Event: "response.created", Data: []byte(`{"type":"response.created","response":{"id":"r","model":"m","status":"in_progress","output":[]}}`)},
		{Event: "response.output_item.added", Data: []byte(`{"type":"response.output_item.added","output_index":0,"item":{"type":"tool_search_call","id":"tsc_1","call_id":"call_9","execution":"client","arguments":null,"status":"in_progress"}}`)},
		{Event: "response.output_item.done", Data: []byte(`{"type":"response.output_item.done","output_index":0,"item":{"type":"tool_search_call","id":"tsc_1","call_id":"call_9","execution":"client","arguments":{"query":"mail"},"status":"completed"}}`)},
		{Event: "response.completed", Data: []byte(`{"type":"response.completed","response":{"id":"r","model":"m","status":"completed","output":[{"type":"tool_search_call","id":"tsc_1","call_id":"call_9","execution":"client","arguments":{"query":"mail"},"status":"completed"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`)},
	} {
		frames, err := stream.Write(frame)
		require.NoError(t, err)
		_, _ = out.Write(formatSSEFrames(frames))
	}
	require.Contains(t, out.String(), `"name":"ToolSearch"`)
	require.Contains(t, out.String(), `{\"query\":\"mail\"}`)
	require.Contains(t, out.String(), `"stop_reason":"tool_use"`)

	body, err := searchExchange(t, true, "", searchHistory).Response([]byte(`{"id":"r","object":"response","model":"m","status":"completed","output":[{"type":"tool_search_call","id":"tsc_1","call_id":"call_9","arguments":{"query":"mail"},"status":"completed"}]}`))
	require.NoError(t, err)
	require.Equal(t, "ToolSearch", gjson.GetBytes(body, "content.0.name").String(), string(body))
	require.Equal(t, "mail", gjson.GetBytes(body, "content.0.input.query").String())
}
