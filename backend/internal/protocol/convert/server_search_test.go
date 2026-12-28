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

// convertResponsesFrames runs Responses event payloads through a stream and a
// buffer for one client protocol and returns both client outputs.
func convertResponsesFrames(t *testing.T, client protocol.ProtocolID, dialect ir.Dialect, payloads ...string) (stream, buffered string) {
	t.Helper()
	open := func() *Exchange {
		x, err := NewExchange([]byte(`{"model":"m","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`),
			Options{Route: Route{Client: client, Upstream: protocol.ProtocolOpenAIResponses, Dialect: dialect}})
		require.NoError(t, err)
		return x
	}
	s, b := open().Stream(), open().Buffer()
	var out strings.Builder
	write := func(frames []sse.Frame, err error) {
		require.NoError(t, err)
		for _, f := range frames {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
	}
	for _, payload := range payloads {
		frame := sse.Frame{Event: gjson.Get(payload, "type").String(), Data: []byte(payload)}
		write(s.Write(frame))
		require.NoError(t, b.Write(frame))
	}
	write(s.Close(nil))
	body, err := b.Close(nil)
	require.NoError(t, err)
	return out.String(), string(body)
}

const (
	xaiSearchAdded = `{"type":"response.output_item.added","output_index":0,"item":{"type":"custom_tool_call","id":"ctc_1","call_id":"xs_1","name":"x_keyword_search","input":""}}`
	xaiSearchInput = `{"type":"response.custom_tool_call_input.delta","output_index":0,"item_id":"ctc_1","delta":"{\"query\":\"q\"}"}`
	xaiSearchDone  = `{"type":"response.output_item.done","output_index":0,"item":{"type":"custom_tool_call","id":"ctc_1","call_id":"xs_1","name":"x_keyword_search","input":"{\"query\":\"q\"}","status":"completed"}}`
	answerDone     = `{"type":"response.output_item.done","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"answer"}]}}`
)

// TestXAIServerSearchIsNotAClientToolCall streams an xAI-run search before an
// answer. xAI routes end normally without a tool call, while the same item
// from another upstream still belongs to the client.
func TestXAIServerSearchIsNotAClientToolCall(t *testing.T) {
	payloads := []string{
		`{"type":"response.created","response":{"id":"resp_1","model":"m","status":"in_progress"}}`,
		xaiSearchAdded, xaiSearchInput, xaiSearchDone, answerDone,
		`{"type":"response.completed","response":{"id":"resp_1","model":"m","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":2}}}`,
	}
	for _, client := range []protocol.ProtocolID{protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIChatCompletions} {
		stream, buffered := convertResponsesFrames(t, client, ir.Dialect{Name: "grok", ServerSearchCalls: true}, payloads...)
		for _, out := range []string{stream, buffered} {
			require.NotContains(t, out, "x_keyword_search")
			require.NotContains(t, out, "tool_use")
			require.NotContains(t, out, "tool_calls\"")
			require.Contains(t, out, "answer")
		}
		stream, buffered = convertResponsesFrames(t, client, ir.Dialect{Name: "openai"}, payloads...)
		require.Contains(t, stream, "x_keyword_search")
		require.Contains(t, buffered, "x_keyword_search")
	}
}

// TestWebSearchCallReachesMessagesClient expects a completed hosted search as
// Anthropic search blocks with its sources, and unfinished calls to stay out.
func TestWebSearchCallReachesMessagesClient(t *testing.T) {
	item := func(status string) string {
		return `{"type":"response.output_item.done","output_index":0,"item":{"type":"web_search_call","id":"ws_abc","status":"` + status + `","action":{"type":"search","query":"go","url":{"odd":1},"sources":[{"type":"url","url":"https://go.dev"},7,{"url":5}]}}}`
	}
	completed := `{"type":"response.completed","response":{"id":"resp_1","model":"m","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":2}}}`
	stream, buffered := convertResponsesFrames(t, protocol.ProtocolAnthropicMessages, ir.Dialect{Name: "openai"}, item("completed"), answerDone, completed)
	content := gjson.Get(buffered, "content")
	require.Equal(t, "server_tool_use", content.Get("0.type").String())
	require.Equal(t, "srvtoolu_ws_abc", content.Get("0.id").String())
	require.Equal(t, "go", content.Get("0.input.query").String())
	require.Equal(t, "srvtoolu_ws_abc", content.Get("1.tool_use_id").String())
	require.JSONEq(t, `[{"type":"web_search_result","url":"https://go.dev","title":"https://go.dev"}]`, content.Get("1.content").Raw)
	require.Equal(t, "answer", content.Get("2.text").String())
	require.Equal(t, "end_turn", gjson.Get(buffered, "stop_reason").String())
	var starts []string
	for line := range strings.Lines(stream) {
		if gjson.Get(line, "type").String() == "content_block_start" {
			require.EqualValues(t, len(starts), gjson.Get(line, "index").Int())
			starts = append(starts, gjson.Get(line, "content_block.type").String())
		}
	}
	require.Equal(t, []string{"server_tool_use", "web_search_tool_result", "text"}, starts)

	stream, buffered = convertResponsesFrames(t, protocol.ProtocolAnthropicMessages, ir.Dialect{Name: "openai"}, item("in_progress"), answerDone, completed)
	require.NotContains(t, stream+buffered, "server_tool_use")
}

// TestWebSearchSourcesAreRequested converts a Messages search tool and expects
// the sources include on OpenAI only.
func TestWebSearchSourcesAreRequested(t *testing.T) {
	for name, want := range map[string]bool{"openai": true, "grok": false} {
		x, err := NewExchange([]byte(`{"model":"m","max_tokens":64,"tools":[{"type":"web_search_20250305","name":"web_search"}],"messages":[{"role":"user","content":"hi"}]}`),
			Options{Route: Route{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolOpenAIResponses, Dialect: ir.Dialect{Name: name, Tools: ir.ToolSupportAllResponses}}})
		require.NoError(t, err)
		body, err := x.UpstreamRequest()
		require.NoError(t, err)
		require.Equal(t, want, strings.Contains(gjson.GetBytes(body, "include").Raw, "web_search_call.action.sources"), string(body))
	}
}

// TestIndexlessParallelToolCallsStaySeparate streams two whole tool calls
// without an index, as Google AI Studio does, and expects both.
func TestIndexlessParallelToolCallsStaySeparate(t *testing.T) {
	x, err := NewExchange([]byte(`{"model":"m","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`),
		Options{Route: Route{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolOpenAIChatCompletions, Dialect: ir.Dialect{Tools: ir.ToolSupportFunction}}})
	require.NoError(t, err)
	b := x.Buffer()
	for _, payload := range []string{
		`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"id":"a","type":"function","function":{"name":"exec","arguments":"{\"cmd\":"}}]}}]}`,
		`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"function":{"arguments":"\"ls\"}"}}]}}]}`,
		`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"id":"b","type":"function","function":{"name":"exec","arguments":"{\"cmd\":\"date\"}"}}]}}]}`,
		`{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`[DONE]`,
	} {
		require.NoError(t, b.Write(sse.Frame{Data: []byte(payload)}))
	}
	body, err := b.Close(nil)
	require.NoError(t, err)
	require.Equal(t, `["ls","date"]`, gjson.GetBytes(body, "content.#.input.cmd").Raw)
}
