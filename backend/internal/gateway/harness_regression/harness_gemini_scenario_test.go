package harness_regression

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// harness_gemini_scenario_test.go covers protocol/codec/generatecontent and
// protocol/convert/carriers.go (capability 16): how tools, media and thinking
// cross between Gemini and the other protocols.

// TestGemini_ToolSemantics covers what Gemini does differently: calls without
// IDs, results as objects and schemas with uppercase type names.
func TestGemini_ToolSemantics(t *testing.T) {
	loop := []byte(`{"contents":[
		{"role":"user","parts":[{"text":"read both"}]},
		{"role":"model","parts":[{"functionCall":{"name":"Read","args":{"path":"a"}}},{"functionCall":{"name":"Read","args":{"path":"b"}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"Read","response":{"output":"alpha"}}},{"functionResponse":{"name":"Read","response":{"output":"bravo"}}}]}]}`)
	for _, target := range []protocol.ProtocolID{messagesProtocol, responsesProtocol, chatProtocol} {
		t.Run(fmt.Sprintf("calls without ids to %s", target), func(t *testing.T) {
			steps := toolSteps(t, target, upstreamRequest(t, geminiProtocol, defaultUpstream(target), loop))
			require.Len(t, steps, 4)
			first, second := steps[0].id, steps[1].id
			require.NotEmpty(t, first)
			require.NotEmpty(t, second)
			require.NotEqual(t, first, second, "two calls of one tool must stay apart")
			requireToolSteps(t, []toolStep{
				call(first, "Read", `{"path":"a"}`), call(second, "Read", `{"path":"b"}`),
				result(first, `{"output":"alpha"}`), result(second, `{"output":"bravo"}`),
			}, steps)
		})
	}

	t.Run("parallel results to gemini", func(t *testing.T) {
		out := upstreamRequest(t, chatProtocol, gemini("gemini-2.5-pro"), parallelLoop(chatProtocol))
		require.JSONEq(t, `["user","model","user"]`, gjson.GetBytes(out, "contents.#.role").Raw, string(out))
		require.JSONEq(t, `[{"file_path":"/work/a.txt"},{"file_path":"/work/b.txt"}]`, gjson.GetBytes(out, "contents.1.parts.#.functionCall.args").Raw)
		require.JSONEq(t, `[{"content":"alpha"},{"content":"bravo"}]`, gjson.GetBytes(out, "contents.2.parts.#.functionResponse.response").Raw)
	})

	t.Run("schema to gemini", func(t *testing.T) {
		out := upstreamRequest(t, chatProtocol, gemini("gemini-2.5-pro"), toolRequest(chatProtocol, ""))
		require.JSONEq(t, `{"type":"OBJECT","properties":{"file_path":{"type":"STRING"}},"required":["file_path"]}`,
			gjson.GetBytes(out, "tools.0.functionDeclarations.0.parameters").Raw)
	})

	// Google's SDKs send enum type names. JSON Schema only knows lowercase ones,
	// and both OpenAI and Anthropic answer 400 to anything else.
	schemaPaths := map[protocol.ProtocolID]string{messagesProtocol: "tools.0.input_schema", responsesProtocol: "tools.0.parameters", chatProtocol: "tools.0.function.parameters"}
	for target, path := range schemaPaths {
		t.Run(fmt.Sprintf("schema from gemini to %s", target), func(t *testing.T) {
			out := upstreamRequest(t, geminiProtocol, defaultUpstream(target), []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
				"tools":[{"functionDeclarations":[{"name":"Read","parameters":{"type":"OBJECT","properties":{"path":{"type":"STRING"},"lines":{"type":"ARRAY","items":{"type":"INTEGER"}}},"required":["path"]}}]}]}`))
			require.JSONEq(t, `{"type":"object","properties":{"path":{"type":"string"},"lines":{"type":"array","items":{"type":"integer"}}},"required":["path"]}`,
				gjson.GetBytes(out, path).Raw)
		})
	}

	t.Run("calls from gemini get ids", func(t *testing.T) {
		reply := []byte(`{"responseId":"r1","modelVersion":"gemini-2.5-pro","candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[
			{"functionCall":{"name":"Read","args":{"path":"a"}}},{"functionCall":{"name":"Read","args":{"path":"b"}}}]}}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":1,"totalTokenCount":6}}`)
		out := clientResponse(t, messagesProtocol, gemini("gemini-2.5-pro"), minimalRequest(messagesProtocol, false), reply)
		require.Equal(t, "tool_use", gjson.GetBytes(out, "stop_reason").String(), "Gemini reports STOP even for tool calls")
		ids := gjson.GetBytes(out, `content.#(type=="tool_use")#.id`).Array()
		require.Len(t, ids, 2)
		require.NotEmpty(t, ids[0].String())
		require.NotEqual(t, ids[0].String(), ids[1].String())
	})
}

// TestGemini_MediaMapping maps inlineData and fileData to the parts of other
// protocols and back.
func TestGemini_MediaMapping(t *testing.T) {
	const imageURL = "https://example.com/a.png"
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"look"},
		{"inlineData":{"mimeType":"image/png","data":"` + pngData + `"}},
		{"fileData":{"mimeType":"image/png","fileUri":"` + imageURL + `"}},
		{"inlineData":{"mimeType":"application/pdf","data":"JVBERi0="}}]}]}`)
	for target, want := range map[protocol.ProtocolID]map[string]string{
		messagesProtocol: {
			"messages.0.content.1.source": `{"type":"base64","media_type":"image/png","data":"` + pngData + `"}`,
			"messages.0.content.2.source": `{"type":"url","url":"` + imageURL + `"}`,
			"messages.0.content.3":        `{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0="}}`,
		},
		responsesProtocol: {
			"input.0.content.1.image_url": `"` + pngURI + `"`,
			"input.0.content.2.image_url": `"` + imageURL + `"`,
			"input.0.content.3.file_data": `"data:application/pdf;base64,JVBERi0="`,
		},
		chatProtocol: {
			"messages.0.content.1.image_url.url":  `"` + pngURI + `"`,
			"messages.0.content.2.image_url.url":  `"` + imageURL + `"`,
			"messages.0.content.3.file.file_data": `"data:application/pdf;base64,JVBERi0="`,
		},
	} {
		t.Run(fmt.Sprintf("gemini to %s", target), func(t *testing.T) {
			out := upstreamRequest(t, geminiProtocol, defaultUpstream(target), body)
			for path, value := range want {
				require.JSONEq(t, value, gjson.GetBytes(out, path).Raw, path)
			}
		})
	}

	sources := map[protocol.ProtocolID]string{
		messagesProtocol: `{"model":"m","max_tokens":1024,"messages":[{"role":"user","content":[
			{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngData + `"}},{"type":"image","source":{"type":"url","url":"` + imageURL + `"}}]}]}`,
		responsesProtocol: `{"model":"m","input":[{"type":"message","role":"user","content":[
			{"type":"input_image","image_url":"` + pngURI + `"},{"type":"input_image","image_url":"` + imageURL + `"}]}]}`,
		chatProtocol: `{"model":"m","messages":[{"role":"user","content":[
			{"type":"image_url","image_url":{"url":"` + pngURI + `"}},{"type":"image_url","image_url":{"url":"` + imageURL + `"}}]}]}`,
	}
	for client, source := range sources {
		t.Run(fmt.Sprintf("%s to gemini", client), func(t *testing.T) {
			parts := gjson.GetBytes(upstreamRequest(t, client, gemini("gemini-2.5-pro"), []byte(source)), "contents.0.parts")
			require.JSONEq(t, `{"mimeType":"image/png","data":"`+pngData+`"}`, parts.Get("0.inlineData").Raw, parts.Raw)
			require.Equal(t, imageURL, parts.Get("1.fileData.fileUri").String(), parts.Raw)
		})
	}
}

// TestGemini_ThinkingSignature returns a thought signature to Gemini unchanged
// after a client of another protocol stored it, and to nobody else.
func TestGemini_ThinkingSignature(t *testing.T) {
	const signature = "Z2VtaW5pLXRob3VnaHQtc2lnbmF0dXJl"
	reply := []byte(`{"responseId":"r1","modelVersion":"gemini-2.5-pro","candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[
		{"text":"plan","thought":true},
		{"functionCall":{"name":"Read","args":{"path":"a"}},"thoughtSignature":"` + signature + `"}]}}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":1,"totalTokenCount":6}}`)
	target := gemini("gemini-2.5-pro")
	calls := new(session.GeminiToolCalls)
	scope := session.GeminiToolScope{APIKeyID: 7, ProviderID: 1, Model: target.model}
	first, err := newSessionExchange(t, messagesProtocol, target, minimalRequest(messagesProtocol, false), calls.CallMemory(scope))
	require.NoError(t, err)
	seen, err := first.Response(reply)
	require.NoError(t, err)
	require.NotContains(t, string(seen), signature, "a client must not mistake it for an Anthropic signature")
	next := mustJSON(t, map[string]any{"model": "m", "max_tokens": 1024, "messages": []any{
		map[string]any{"role": "user", "content": "read"},
		map[string]any{"role": "assistant", "content": gjson.GetBytes(seen, "content").Value()},
		map[string]any{"role": "user", "content": []any{map[string]any{
			"type": "tool_result", "tool_use_id": gjson.GetBytes(seen, `content.#(type=="tool_use").id`).String(), "content": "ok",
		}}},
	}})

	continued := func(t *testing.T, scope session.GeminiToolScope) string {
		exchange, err := newSessionExchange(t, messagesProtocol, target, next, calls.CallMemory(scope))
		require.NoError(t, err)
		out, err := exchange.UpstreamRequest()
		require.NoError(t, err)
		requireValidRequest(t, geminiProtocol, out)
		part := gjson.GetBytes(out, "contents.1.parts.@reverse.0")
		require.Equal(t, "Read", part.Get("functionCall.name").String(), string(out))
		return part.Get("thoughtSignature").String()
	}
	t.Run("round trip", func(t *testing.T) { require.Equal(t, signature, continued(t, scope)) })
	t.Run("not shared with another key", func(t *testing.T) {
		other := scope
		other.APIKeyID = 8
		require.NotEqual(t, signature, continued(t, other))
	})
	t.Run("not shared with another provider", func(t *testing.T) {
		other := scope
		other.ProviderID = 2
		require.NotEqual(t, signature, continued(t, other))
	})
	t.Run("not sent to openai", func(t *testing.T) {
		out := upstreamRequest(t, messagesProtocol, gpt("gpt-5.4"), next)
		require.NotContains(t, string(out), signature)
		require.NotContains(t, string(out), ir.CarrierPrefix)
	})
	// Gemini 3 rejects history whose calls carry no signature at all.
	t.Run("unsigned history gets the placeholder", func(t *testing.T) {
		out := upstreamRequest(t, chatProtocol, gemini("gemini-3-pro-preview"), parallelLoop(chatProtocol))
		require.Equal(t, protocol.DummyThoughtSignature, gjson.GetBytes(out, "contents.1.parts.0.thoughtSignature").String(), string(out))
	})
}
