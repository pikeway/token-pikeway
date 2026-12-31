package convert

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// TestToolCallIDsFitUpstream replays calls whose IDs another vendor issued. The
// upstream must get IDs it accepts, call and result must keep matching, and
// acceptable IDs must stay as they are.
func TestToolCallIDsFitUpstream(t *testing.T) {
	const chat, responses, messages = protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAIResponses, protocol.ProtocolAnthropicMessages
	long := "toolu_" + strings.Repeat("a", 80)
	call := func(id string) string {
		return `{"model":"m","messages":[{"role":"user","content":"hi"},
			{"role":"assistant","tool_calls":[{"id":"` + id + `","type":"function","function":{"name":"f","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"` + id + `","content":"ok"}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}]}`
	}
	for _, tc := range []struct {
		name             string
		client, upstream protocol.ProtocolID
		body, id         string
		paths            [2]string // call and result ID in the upstream request
		pattern          string
		rewritten        bool
	}{
		{
			"kimi ID to messages", chat, messages, call("functions.f:0"), "functions.f:0",
			[2]string{"messages.1.content.0.id", "messages.2.content.0.tool_use_id"},
			`^functions_f_0_[0-9a-f]{16}$`, true,
		},
		{
			"valid ID to messages", chat, messages, call("call_1-A"), "call_1-A",
			[2]string{"messages.1.content.0.id", "messages.2.content.0.tool_use_id"},
			`^call_1-A$`, false,
		},
		{
			"long ID to responses", chat, responses, call(long), long,
			[2]string{"input.1.call_id", "input.2.call_id"},
			`^toolu_a+_[0-9a-f]{16}$`, true,
		},
		{
			"punctuation is fine for responses", chat, responses, call("functions.f:0"), "functions.f:0",
			[2]string{"input.1.call_id", "input.2.call_id"},
			`^functions\.f:0$`, false,
		},
		{
			"long ID to chat", messages, chat, `{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"},
			{"role":"assistant","content":[{"type":"tool_use","id":"` + long + `","name":"f","input":{}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + long + `","content":"ok"}]}]}`, long,
			[2]string{"messages.1.tool_calls.0.id", "messages.2.tool_call_id"},
			`^toolu_a+_[0-9a-f]{16}$`, true,
		},
		{
			"same protocol", chat, chat, call(long), long,
			[2]string{"messages.1.tool_calls.0.id", "messages.2.tool_call_id"},
			`^toolu_a{80}$`, false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exchange, err := NewExchange([]byte(tc.body), Options{Route: Route{Client: tc.client, Upstream: tc.upstream}})
			require.NoError(t, err)
			body, err := exchange.UpstreamRequest()
			require.NoError(t, err)
			got := gjson.GetBytes(body, tc.paths[0]).String()
			require.Regexp(t, regexp.MustCompile(tc.pattern), got, string(body))
			require.Equal(t, got, gjson.GetBytes(body, tc.paths[1]).String(), string(body))
			if tc.rewritten {
				require.LessOrEqual(t, len(got), maxOpenAICallIDLength)
			}
			rewrites := 0
			for _, loss := range exchange.Losses() {
				if loss.Kind == ir.LossIDRewritten && strings.HasSuffix(loss.Path, ".call_id") {
					rewrites++
				}
			}
			require.Equal(t, map[bool]int{true: 2}[tc.rewritten], rewrites)
		})
	}
	require.NotEqual(t, legalToolCallID("a.b", messages), legalToolCallID("a:b", messages), "different calls stay apart")
}

// TestToolContractAcrossProtocols follows one namespaced tool, forced by name
// and answered with an image, into every text upstream.
func TestToolContractAcrossProtocols(t *testing.T) {
	const body = `{"model":"m","input":[
		{"role":"user","content":"look"},
		{"type":"function_call","call_id":"call_1","namespace":"browser","name":"shot","arguments":"{\"tab\":1}"},
		{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"done"},{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="}]}],
		"tools":[{"type":"namespace","name":"browser","tools":[{"type":"function","name":"shot","parameters":{"type":"object","properties":{"tab":{"type":"integer"}}}}]}],
		"tool_choice":{"type":"function","namespace":"browser","name":"shot"}}`
	for upstream, paths := range map[protocol.ProtocolID]struct{ declared, called, forced, callID, resultID string }{
		protocol.ProtocolOpenAIChatCompletions: {"tools.0.function.name", "messages.1.tool_calls.0.function.name", "tool_choice.function.name", "messages.1.tool_calls.0.id", "messages.2.tool_call_id"},
		protocol.ProtocolAnthropicMessages:     {"tools.0.name", "messages.1.content.0.name", "tool_choice.name", "messages.1.content.0.id", "messages.2.content.0.tool_use_id"},
		protocol.ProtocolGeminiGenerateContent: {"tools.0.functionDeclarations.0.name", "contents.1.parts.0.functionCall.name", "toolConfig.functionCallingConfig.allowedFunctionNames.0", "", ""},
	} {
		t.Run(string(upstream), func(t *testing.T) {
			exchange, err := NewExchange([]byte(body), Options{Route: Route{Client: protocol.ProtocolOpenAIResponses, Upstream: upstream}})
			require.NoError(t, err)
			out, err := exchange.UpstreamRequest()
			require.NoError(t, err)
			declared := gjson.GetBytes(out, paths.declared).String()
			require.Contains(t, declared, "shot", string(out))
			require.Contains(t, declared, "browser", string(out))
			require.Equal(t, declared, gjson.GetBytes(out, paths.called).String(), string(out))
			require.Equal(t, declared, gjson.GetBytes(out, paths.forced).String(), string(out))
			if paths.callID != "" {
				require.Equal(t, "call_1", gjson.GetBytes(out, paths.callID).String(), string(out))
				require.Equal(t, "call_1", gjson.GetBytes(out, paths.resultID).String(), string(out))
			}
			require.Contains(t, string(out), "iVBORw0KGgo=", "the image of the tool result must reach the model")
		})
	}
}
