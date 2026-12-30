package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// gemini_content_scenario_test.go covers Gemini request parts across registry.go,
// exchange.go, protocol/codec/generatecontent and the request encoders of the
// other text protocols.

// TestGeminiContentAcrossProtocols decodes every Gemini part kind once and
// follows it into the other text protocols. A Gemini thought signature belongs
// to Gemini, so no other upstream may receive it.
func TestGeminiContentAcrossProtocols(t *testing.T) {
	const signature = "c2lnbmF0dXJl"
	const body = `{"contents":[
		{"role":"user","parts":[{"text":"look"},
			{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}},
			{"fileData":{"mimeType":"image/jpeg","fileUri":"https://files.example/cat.jpg"}}]},
		{"role":"model","parts":[{"text":"considering","thought":true},
			{"functionCall":{"id":"call_7","name":"zoom","args":{"factor":2}},"thoughtSignature":"` + signature + `"}]},
		{"role":"user","parts":[{"functionResponse":{"id":"call_7","name":"zoom","response":{"result":"closer"}}}]}],
		"tools":[{"functionDeclarations":[{"name":"zoom","parameters":{"type":"OBJECT","properties":{"factor":{"type":"INTEGER"}}}}]}]}`

	request, err := DecodeRequest(protocol.ProtocolGeminiGenerateContent, []byte(body))
	require.NoError(t, err)
	var media []*ir.Media
	var reasoning *ir.Reasoning
	var call *ir.ToolCall
	var result *ir.ToolResult
	for _, message := range request.Messages {
		for _, part := range message.Parts {
			switch part.Kind {
			case ir.PartMedia:
				media = append(media, part.Media)
			case ir.PartReasoning:
				reasoning = part.Reasoning
			case ir.PartToolCall:
				call = part.Call
			case ir.PartToolResult:
				result = part.Result
			}
		}
	}
	require.Len(t, media, 2)
	require.Equal(t, ir.MediaImage, media[0].Type)
	require.Equal(t, "iVBORw0KGgo=", media[0].Data)
	require.Equal(t, "https://files.example/cat.jpg", media[1].Data)
	require.NotNil(t, reasoning)
	require.NotNil(t, call)
	require.Equal(t, "zoom", call.Tool.Name)
	require.NotNil(t, result)
	require.Equal(t, call.CallID, result.CallID)

	for upstream, paths := range map[protocol.ProtocolID]struct{ callID, resultID, name, arguments string }{
		protocol.ProtocolOpenAIChatCompletions: {"messages.1.tool_calls.0.id", "messages.2.tool_call_id", "messages.1.tool_calls.0.function.name", "messages.1.tool_calls.0.function.arguments"},
		protocol.ProtocolAnthropicMessages:     {`messages.1.content.#(type=="tool_use").id`, "messages.2.content.0.tool_use_id", `messages.1.content.#(type=="tool_use").name`, `messages.1.content.#(type=="tool_use").input`},
		protocol.ProtocolOpenAIResponses:       {`input.#(type=="function_call").call_id`, `input.#(type=="function_call_output").call_id`, `input.#(type=="function_call").name`, `input.#(type=="function_call").arguments`},
	} {
		t.Run(string(upstream), func(t *testing.T) {
			exchange, err := NewExchange([]byte(body), Options{
				Route: Route{Client: protocol.ProtocolGeminiGenerateContent, Upstream: upstream}, ClientModel: "m",
			})
			require.NoError(t, err)
			out, err := exchange.UpstreamRequest()
			require.NoError(t, err)
			require.Equal(t, "call_7", gjson.GetBytes(out, paths.callID).String(), string(out))
			require.Equal(t, "call_7", gjson.GetBytes(out, paths.resultID).String(), string(out))
			require.Equal(t, "zoom", gjson.GetBytes(out, paths.name).String(), string(out))
			require.JSONEq(t, `{"factor":2}`, gjson.GetBytes(out, paths.arguments).String(), string(out))
			require.Contains(t, string(out), "iVBORw0KGgo=")
			require.Contains(t, string(out), "https://files.example/cat.jpg")
			require.Contains(t, string(out), "closer")
			require.NotContains(t, string(out), signature)
		})
	}
}
