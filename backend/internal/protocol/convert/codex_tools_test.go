package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// TestCodexNumbersBecomeIntegers converts tools whose integer parameters Codex
// declares as number.
func TestCodexNumbersBecomeIntegers(t *testing.T) {
	const body = `{"model":"m","input":"go","tools":[
		{"type":"function","name":"exec_command","parameters":{"type":"object","properties":{
			"cmd":{"type":"string"},"yield_time_ms":{"type":"number"},"timeout_ms":{"type":["number","null"]},"ratio":{"type":"number"}}}},
		{"type":"namespace","name":"web","description":"d","tools":[{"type":"function","name":"run","parameters":{"type":"object","properties":{
			"open":{"type":"array","items":{"type":"object","properties":{"lineno":{"anyOf":[{"type":"number"},{"type":"null"}]}}}}}}}]},
		{"type":"function","name":"move","parameters":{"type":"object","properties":{"timeout_ms":{"type":"number"}}}}]}`
	schemas := func(upstream protocol.ProtocolID, path string) []gjson.Result {
		out, _ := convertWithLimits(t, protocol.ProtocolOpenAIResponses, upstream, ir.Dialect{}, body, upstream != protocol.ProtocolGeminiGenerateContent)
		return gjson.Get(out, path).Array()
	}

	for upstream, path := range map[protocol.ProtocolID]string{
		protocol.ProtocolOpenAIChatCompletions: "tools.#.function.parameters",
		protocol.ProtocolAnthropicMessages:     "tools.#.input_schema",
	} {
		t.Run(string(upstream), func(t *testing.T) {
			tools := schemas(upstream, path)
			require.Len(t, tools, 3)
			require.Equal(t, "integer", tools[0].Get("properties.yield_time_ms.type").String())
			require.JSONEq(t, `["integer","null"]`, tools[0].Get("properties.timeout_ms.type").Raw)
			require.Equal(t, "number", tools[0].Get("properties.ratio.type").String(), "not an integer in Codex")
			require.Equal(t, "integer", tools[1].Get("properties.open.items.properties.lineno.anyOf.0.type").String())
			require.Equal(t, "number", tools[2].Get("properties.timeout_ms.type").String(), "not a Codex tool")
		})
	}
	t.Run("native request", func(t *testing.T) {
		tools := schemas(protocol.ProtocolOpenAIResponses, "tools.#.parameters")
		require.Equal(t, "number", tools[0].Get("properties.yield_time_ms.type").String())
	})
}

// TestBareNamespacedCalls resolves calls that leave out the namespace of their
// tool, in the history and in the answer.
func TestBareNamespacedCalls(t *testing.T) {
	const scoped = `{"type":"namespace","name":"shell","description":"d","tools":[{"type":"function","name":"exec","parameters":{"type":"object"}}]}`
	request := func(tools string) string {
		return `{"model":"m","tools":[` + tools + `],"input":[{"type":"message","role":"user","content":"go"},
			{"type":"function_call","call_id":"c1","name":"exec","arguments":"{}"},
			{"type":"function_call_output","call_id":"c1","output":"ok"}]}`
	}
	convert := func(t *testing.T, tools string) (called string, answer gjson.Result) {
		x, err := NewExchange([]byte(request(tools)), Options{Route: Route{Client: protocol.ProtocolOpenAIResponses, Upstream: protocol.ProtocolAnthropicMessages}})
		require.NoError(t, err)
		out, err := x.UpstreamRequest()
		require.NoError(t, err)
		back, err := x.Response([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"m","stop_reason":"tool_use",
			"content":[{"type":"tool_use","id":"toolu_1","name":"exec","input":{}}],"usage":{"input_tokens":1,"output_tokens":1}}`))
		require.NoError(t, err)
		return gjson.GetBytes(out, "messages.1.content.0.name").String(), gjson.GetBytes(back, "output.0")
	}

	t.Run("one namespace", func(t *testing.T) {
		called, answer := convert(t, scoped)
		require.Equal(t, "shell__exec", called)
		require.Equal(t, "exec", answer.Get("name").String())
		require.Equal(t, "shell", answer.Get("namespace").String())
	})
	t.Run("direct tool has the name", func(t *testing.T) {
		called, answer := convert(t, scoped+`,{"type":"function","name":"exec","parameters":{"type":"object"}}`)
		require.Equal(t, "exec", called)
		require.Empty(t, answer.Get("namespace").String())
	})
	t.Run("two namespaces", func(t *testing.T) {
		called, answer := convert(t, scoped+`,{"type":"namespace","name":"remote","description":"d","tools":[{"type":"function","name":"exec","parameters":{"type":"object"}}]}`)
		require.Equal(t, "exec", called)
		require.Empty(t, answer.Get("namespace").String())
	})
}

// TestIncompleteToolOutputIsError converts the output of an aborted Codex tool.
func TestIncompleteToolOutputIsError(t *testing.T) {
	request := func(status string) string {
		return `{"model":"m","tools":[{"type":"function","name":"run","parameters":{"type":"object"}}],"input":[{"type":"message","role":"user","content":"go"},
			{"type":"function_call","call_id":"c1","name":"run","arguments":"{}"},
			{"type":"function_call_output","call_id":"c1","status":"` + status + `","output":"half"}]}`
	}
	for status, failed := range map[string]bool{"incomplete": true, "completed": false} {
		t.Run(status, func(t *testing.T) {
			out, _ := convertWithLimits(t, protocol.ProtocolOpenAIResponses, protocol.ProtocolAnthropicMessages, ir.Dialect{}, request(status), false)
			result := gjson.Get(out, "messages.2.content.0")
			require.Equal(t, failed, result.Get("is_error").Bool(), out)

			out, _ = convertWithLimits(t, protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIResponses, ir.Dialect{}, request(status), false)
			require.Equal(t, status, gjson.Get(out, "input.2.status").String(), out)
			require.Equal(t, "half", gjson.Get(out, "input.2.output").String(), out)
		})
	}
}
