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
