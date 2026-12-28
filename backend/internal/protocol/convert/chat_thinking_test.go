package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// chatThinkingExchange builds a Chat request for target.
func chatThinkingExchange(t *testing.T, target protocol.ProtocolID, scheme, messages string) *Exchange {
	t.Helper()
	x, err := NewExchange([]byte(`{"model":"m","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}`+messages+`]}`), Options{Route: Route{
		Client: protocol.ProtocolOpenAIChatCompletions, Upstream: target, Dialect: ir.Dialect{ReplayScheme: scheme},
	}, Runtime: newDeterministicRuntime()})
	require.NoError(t, err)
	return x
}

// TestSignedThinkingSurvivesChatToolLoop returns Claude's thinking blocks to a
// Chat client and rebuilds them, exact text included, from its next request.
func TestSignedThinkingSurvivesChatToolLoop(t *testing.T) {
	const blocks = `[{"type":"thinking","thinking":"Read a file.","signature":"c2ln"},{"type":"redacted_thinking","data":"aGlkZGVu"},{"type":"tool_use","id":"toolu_1","name":"read","input":{"p":1}}]`
	body, err := chatThinkingExchange(t, protocol.ProtocolAnthropicMessages, ir.SchemeAnthropic, "").Response([]byte(
		`{"id":"msg_1","type":"message","role":"assistant","model":"m","content":` + blocks + `,"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`))
	require.NoError(t, err)
	message := gjson.GetBytes(body, "choices.0.message")
	require.Equal(t, "Read a file.", message.Get("reasoning_content").String())
	require.Equal(t, `[0,1]`, message.Get("reasoning_details.#.index").Raw)
	require.Equal(t, `["anthropic-claude-v1","anthropic-claude-v1"]`, message.Get("reasoning_details.#.format").Raw)

	history := `,` + message.Raw + `,{"role":"tool","tool_call_id":"toolu_1","content":"ok"}`
	out, err := chatThinkingExchange(t, protocol.ProtocolAnthropicMessages, ir.SchemeAnthropic, history).UpstreamRequest()
	require.NoError(t, err)
	content := gjson.GetBytes(out, "messages.1.content")
	require.Equal(t, `["thinking","redacted_thinking","tool_use"]`, content.Get("#.type").Raw, string(out))
	require.Equal(t, "Read a file.", content.Get("0.thinking").String())
	require.Equal(t, "c2ln", content.Get("0.signature").String())
	require.Equal(t, "aGlkZGVu", content.Get("1.data").String())

	out, err = chatThinkingExchange(t, protocol.ProtocolOpenAIResponses, ir.SchemeOpenAI, history).UpstreamRequest()
	require.NoError(t, err)
	require.NotContains(t, string(out), "c2ln")
	require.NotContains(t, string(out), "reasoning_details")

	stream := chatThinkingExchange(t, protocol.ProtocolAnthropicMessages, ir.SchemeAnthropic, "").Stream()
	var streamed []string
	for _, data := range []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Read a file."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"c2ln"}}`,
		`{"type":"content_block_stop","index":0}`,
	} {
		frames, err := stream.Write(sse.Frame{Event: gjson.Get(data, "type").String(), Data: []byte(data)})
		require.NoError(t, err)
		for _, frame := range frames {
			if detail := gjson.GetBytes(frame.Data, "choices.0.delta.reasoning_details.0"); detail.Exists() {
				streamed = append(streamed, detail.Raw)
			}
		}
	}
	require.Equal(t, []string{message.Get("reasoning_details.0").Raw}, streamed)
}

// TestForeignReasoningDetailsAreIgnored keeps a request usable when a client
// sends entries of another issuer or malformed values.
func TestForeignReasoningDetailsAreIgnored(t *testing.T) {
	for _, details := range []string{`"x"`, `[1,{"type":"reasoning.encrypted","format":"anthropic-claude-v1","data":"bare"},{"type":"reasoning.text","text":"t"}]`} {
		out, err := chatThinkingExchange(t, protocol.ProtocolAnthropicMessages, ir.SchemeAnthropic,
			`,{"role":"assistant","content":"hello","reasoning_details":`+details+`},{"role":"user","content":"go"}`).UpstreamRequest()
		require.NoError(t, err)
		require.Equal(t, `["text"]`, gjson.GetBytes(out, "messages.1.content.#.type").Raw, string(out))
	}
}
