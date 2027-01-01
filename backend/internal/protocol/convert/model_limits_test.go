package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/testkit"
)

// convertWithLimits converts body and checks that the recorded losses explain
// every difference between the two requests.
func convertWithLimits(t *testing.T, client, upstream protocol.ProtocolID, dialect ir.Dialect, body string, explained bool) (string, []ir.Loss) {
	t.Helper()
	x, err := NewExchange([]byte(body), Options{Route: Route{Client: client, Upstream: upstream, Dialect: dialect}})
	require.NoError(t, err)
	out, err := x.UpstreamRequest()
	require.NoError(t, err)
	if explained {
		codec, err := lookupClientCodec(upstream)
		require.NoError(t, err)
		converted, err := codec.DecodeRequest(out)
		require.NoError(t, err)
		diff, err := testkit.VerifyEssence(ir.Essence(x.origReq), ir.Essence(converted), x.Losses())
		require.NoError(t, err)
		require.Empty(t, diff, testkit.FormatJSONDiff(diff))
	}
	return string(out), x.Losses()
}

// TestConversationEndsWithUserTurn sends conversations that end with an
// assistant turn to models that refuse them.
func TestConversationEndsWithUserTurn(t *testing.T) {
	strict := ir.Dialect{RejectsFinalModelTurn: true}
	const answer = `{"model":"m","messages":[{"role":"user","content":"list"},{"role":"assistant","content":"1. a"}]}`

	t.Run("Messages", func(t *testing.T) {
		out, losses := convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages, strict, answer, true)
		require.Equal(t, "1. a", gjson.Get(out, "messages.1.content.0.text").String(), out)
		require.Equal(t, "user", gjson.Get(out, "messages.2.role").String(), out)
		require.Equal(t, continueTurnText, gjson.Get(out, "messages.2.content.0.text").String(), out)
		require.Contains(t, losses, ir.Loss{Kind: ir.LossFinalTurnAdded, Path: "messages", Detail: continueTurnText})
	})
	t.Run("GenerateContent", func(t *testing.T) {
		out, _ := convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolGeminiGenerateContent, strict, answer, true)
		require.Equal(t, "user", gjson.Get(out, "contents.2.role").String(), out)
		require.Equal(t, continueTurnText, gjson.Get(out, "contents.2.parts.0.text").String(), out)
	})
	t.Run("model that continues a prefilled answer", func(t *testing.T) {
		out, _ := convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages, ir.Dialect{}, answer, true)
		require.Len(t, gjson.Get(out, "messages").Array(), 2, out)
	})
	t.Run("tool result is a user turn", func(t *testing.T) {
		out, _ := convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages, strict, `{"model":"m",
			"tools":[{"type":"function","function":{"name":"run","parameters":{"type":"object"}}}],
			"messages":[{"role":"user","content":"go"},
			{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"run","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"c1","content":"ok"}]}`, true)
		require.Len(t, gjson.Get(out, "messages").Array(), 3, out)
	})
	t.Run("native request", func(t *testing.T) {
		out, _ := convertWithLimits(t, protocol.ProtocolAnthropicMessages, protocol.ProtocolAnthropicMessages, strict,
			`{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"list"},{"role":"assistant","content":"1. a"}]}`, true)
		require.Len(t, gjson.Get(out, "messages").Array(), 2, out)
	})
}

// TestTrailingReasoningIsRemoved converts the history Codex keeps after an
// interrupted turn, which ends with a reasoning item.
func TestTrailingReasoningIsRemoved(t *testing.T) {
	const reasoning = `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"thinking"}]}`
	const message = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"partly"}]}`
	input := func(items string) string {
		return `{"model":"m","input":[{"type":"message","role":"user","content":"Say OK."}` + items + `]}`
	}
	for _, upstream := range []struct {
		protocol protocol.ProtocolID
		turns    string
		dialect  ir.Dialect
	}{
		{protocol.ProtocolGeminiGenerateContent, "contents", ir.Dialect{ReplayScheme: ir.SchemeAntigravityClaude}},
		{protocol.ProtocolAnthropicMessages, "messages", ir.Dialect{ReasoningHistory: ir.HistoryAll}},
	} {
		t.Run(string(upstream.protocol), func(t *testing.T) {
			out, _ := convertWithLimits(t, protocol.ProtocolOpenAIResponses, upstream.protocol, upstream.dialect, input(","+reasoning), true)
			require.Len(t, gjson.Get(out, upstream.turns).Array(), 1, out)
			require.Equal(t, "user", gjson.Get(out, upstream.turns+".0.role").String(), out)

			out, _ = convertWithLimits(t, protocol.ProtocolOpenAIResponses, upstream.protocol, upstream.dialect, input(","+message+","+reasoning), true)
			require.Len(t, gjson.Get(out, upstream.turns).Array(), 2, out)
			require.NotContains(t, out, "thinking", "only the answer remains")
		})
	}
}

// TestForcedToolsBecomeOptional downgrades a required call for models that
// refuse it and keeps the schema as an instruction where the upstream would force it.
func TestForcedToolsBecomeOptional(t *testing.T) {
	const tools = `"tools":[{"type":"function","function":{"name":"run","parameters":{"type":"object"}}}]`
	strict := ir.Dialect{RejectsForcedTools: true}
	for name, choice := range map[string]string{
		"any":   `"required"`,
		"named": `{"type":"function","function":{"name":"run"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"model":"m",` + tools + `,"tool_choice":` + choice + `,"messages":[{"role":"user","content":"go"}]}`
			out, losses := convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages, strict, body, true)
			require.Equal(t, "auto", gjson.Get(out, "tool_choice.type").String(), out)
			require.Contains(t, losses, ir.Loss{Kind: ir.LossToolChoiceApproximated, Path: "tool_choice"})

			out, _ = convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages, ir.Dialect{}, body, true)
			require.NotEqual(t, "auto", gjson.Get(out, "tool_choice.type").String(), out)
		})
	}

	t.Run("response schema on Antigravity", func(t *testing.T) {
		body := `{"model":"m","messages":[{"role":"user","content":"go"}],"response_format":{"type":"json_schema",
			"json_schema":{"name":"r","schema":{"type":"object","properties":{"city":{"type":"string"}}}}}}`
		out, losses := convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolGeminiGenerateContent,
			ir.Dialect{RejectsForcedTools: true, SchemaDialect: ir.SchemaAntigravity}, body, false)
		require.False(t, gjson.Get(out, "generationConfig.responseSchema").Exists(), out)
		require.False(t, gjson.Get(out, "generationConfig.responseMimeType").Exists(), out)
		require.Equal(t, "AUTO", gjson.Get(out, "toolConfig.functionCallingConfig.mode").String(), out)
		require.Contains(t, gjson.Get(out, "systemInstruction.parts.0.text").String(), `"city"`, out)
		require.Contains(t, losses, ir.Loss{Kind: ir.LossOutputFormatApproximated, Path: "output", Detail: "system_prompt"})

		out, _ = convertWithLimits(t, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolGeminiGenerateContent,
			ir.Dialect{SchemaDialect: ir.SchemaAntigravity}, body, false)
		require.True(t, gjson.Get(out, "generationConfig.responseSchema").Exists(), out)
	})
}

// TestAllowedToolsLimitMessagesDeclarations expects Messages upstreams, which
// have no allowed_tools selection, to receive only the selected tools.
func TestAllowedToolsLimitMessagesDeclarations(t *testing.T) {
	request := func(allowed string) string {
		return `{"model":"m","input":"go","tools":[
			{"type":"function","name":"read","parameters":{"type":"object"}},
			{"type":"custom","name":"patch"},
			{"type":"namespace","name":"fs","description":"d","tools":[{"type":"function","name":"remove","parameters":{"type":"object"}}]},
			{"type":"web_search"}],
			"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[` + allowed + `]}}`
	}
	names := func(out string) []string {
		var list []string
		for _, tool := range gjson.Get(out, "tools.#.name").Array() {
			list = append(list, tool.String())
		}
		return list
	}
	for name, tc := range map[string]struct {
		allowed string
		want    []string
	}{
		"function":   {`{"type":"function","name":"read"}`, []string{"read"}},
		"custom":     {`{"type":"custom","name":"patch"}`, []string{"patch"}},
		"namespaced": {`{"type":"function","namespace":"fs","name":"remove"}`, []string{"fs__remove"}},
		"hosted":     {`{"type":"function","name":"read"},{"type":"web_search"}`, []string{"read", "web_search"}},
		"undeclared": {`{"type":"function","name":"gone"}`, []string{"read", "patch", "fs__remove", "web_search"}},
	} {
		t.Run(name, func(t *testing.T) {
			out, _ := convertWithLimits(t, protocol.ProtocolOpenAIResponses, protocol.ProtocolAnthropicMessages, ir.Dialect{}, request(tc.allowed), false)
			require.Equal(t, tc.want, names(out), out)
		})
	}
	_, losses := convertWithLimits(t, protocol.ProtocolOpenAIResponses, protocol.ProtocolAnthropicMessages, ir.Dialect{}, request(`{"type":"function","name":"read"}`), false)
	require.Contains(t, losses, ir.Loss{Kind: ir.LossToolNotAllowed, Path: "tools[1]"})
}
