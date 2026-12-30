package harness_regression

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// harness_tools_scenario_test.go covers tool conversion in
// protocol/convert/tools_*.go, protocol/ir/sequencer.go and the request codecs
// (capability 11, bugs 3 and 5).

const (
	// pngData is a one-pixel image in the base64 form every protocol carries.
	pngData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	pngURI  = "data:image/png;base64," + pngData
)

// toolRequest declares the Read tool and one tool_choice in client's syntax.
func toolRequest(client protocol.ProtocolID, choice string) []byte {
	const schema = `{"type":"object","properties":{"file_path":{"type":"string"}},"required":["file_path"]}`
	if choice != "" {
		choice = `,"tool_choice":` + choice
	}
	switch client {
	case messagesProtocol:
		return []byte(`{"model":"m","max_tokens":1024,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"Read","input_schema":` + schema + `}]` + choice + `}`)
	case responsesProtocol:
		return []byte(`{"model":"m","input":"hi","tools":[{"type":"function","name":"Read","parameters":` + schema + `}]` + choice + `}`)
	default:
		return []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"Read","parameters":` + schema + `}}]` + choice + `}`)
	}
}

// parallelLoop is a finished round of two calls whose results return in order.
func parallelLoop(client protocol.ProtocolID) []byte {
	switch client {
	case messagesProtocol:
		return []byte(`{"model":"m","max_tokens":1024,"messages":[
			{"role":"user","content":"read both"},
			{"role":"assistant","content":[
				{"type":"tool_use","id":"call_a","name":"Read","input":{"file_path":"/work/a.txt"}},
				{"type":"tool_use","id":"call_b","name":"Read","input":{"file_path":"/work/b.txt"}}]},
			{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"call_a","content":"alpha"},
				{"type":"tool_result","tool_use_id":"call_b","content":"bravo"}]}]}`)
	case responsesProtocol:
		return []byte(`{"model":"m","input":[
			{"type":"message","role":"user","content":"read both"},
			{"type":"function_call","call_id":"call_a","name":"Read","arguments":"{\"file_path\":\"/work/a.txt\"}"},
			{"type":"function_call","call_id":"call_b","name":"Read","arguments":"{\"file_path\":\"/work/b.txt\"}"},
			{"type":"function_call_output","call_id":"call_a","output":"alpha"},
			{"type":"function_call_output","call_id":"call_b","output":"bravo"}]}`)
	default:
		return []byte(`{"model":"m","messages":[
			{"role":"user","content":"read both"},
			{"role":"assistant","content":null,"tool_calls":[
				{"id":"call_a","type":"function","function":{"name":"Read","arguments":"{\"file_path\":\"/work/a.txt\"}"}},
				{"id":"call_b","type":"function","function":{"name":"Read","arguments":"{\"file_path\":\"/work/b.txt\"}"}}]},
			{"role":"tool","tool_call_id":"call_a","content":"alpha"},
			{"role":"tool","tool_call_id":"call_b","content":"bravo"}]}`)
	}
}

// TestToolSchema_CallIDPairing keeps every call paired with its own result,
// with the ID the upstream issued.
func TestToolSchema_CallIDPairing(t *testing.T) {
	clients := []protocol.ProtocolID{messagesProtocol, responsesProtocol, chatProtocol}
	want := []toolStep{
		call("call_a", "Read", `{"file_path":"/work/a.txt"}`),
		call("call_b", "Read", `{"file_path":"/work/b.txt"}`),
		result("call_a", "alpha"),
		result("call_b", "bravo"),
	}
	for _, client := range clients {
		for _, target := range clients {
			if client == target {
				continue
			}
			t.Run(fmt.Sprintf("history/%s to %s", client, target), func(t *testing.T) {
				out := upstreamRequest(t, client, defaultUpstream(target), parallelLoop(client))
				requireToolSteps(t, want, toolSteps(t, target, out))
			})
		}
	}

	t.Run("parallel calls share one message", func(t *testing.T) {
		messages := gjson.GetBytes(upstreamRequest(t, responsesProtocol, claude("claude-sonnet-4-5"), parallelLoop(responsesProtocol)), "messages")
		require.Len(t, messages.Array(), 3, messages.Raw)
		require.Len(t, messages.Get("1.content").Array(), 2)
		require.Len(t, messages.Get("2.content").Array(), 2)

		messages = gjson.GetBytes(upstreamRequest(t, responsesProtocol, gptChat("gpt-5.4"), parallelLoop(responsesProtocol)), "messages")
		require.Len(t, messages.Array(), 4, messages.Raw)
		require.Len(t, messages.Get("1.tool_calls").Array(), 2)
	})

	// The client echoes the ID it was given; the upstream must recognise it.
	ids := []string{
		"call_Q0zqk5lsUv1yP5qk1Xo0Wm3a",
		"toolu_01A09q90qw90lq917835lq9a",
		"toolu_vrtx_01A09q90qw90lq917835lq9",
		"functions.Read:0",
		"chatcmpl-tool-9f8e7d6c5b4a",
	}
	for _, client := range []protocol.ProtocolID{messagesProtocol, chatProtocol} {
		for _, id := range ids {
			t.Run(fmt.Sprintf("round trip/%s/%s", client, id), func(t *testing.T) {
				target := gpt("gpt-5.4")
				reply := mustJSON(t, map[string]any{
					"id": "resp_1", "object": "response", "status": "completed", "model": "gpt-5.4",
					"output": []any{map[string]any{"type": "function_call", "id": "fc_1", "call_id": id, "name": "Read", "arguments": "{}", "status": "completed"}},
				})
				seen := clientResponse(t, client, target, minimalRequest(client, false), reply)

				var next map[string]any
				if client == messagesProtocol {
					next = map[string]any{"model": "m", "max_tokens": 1024, "messages": []any{
						map[string]any{"role": "user", "content": "read"},
						map[string]any{"role": "assistant", "content": gjson.GetBytes(seen, "content").Value()},
						map[string]any{"role": "user", "content": []any{map[string]any{
							"type": "tool_result", "tool_use_id": gjson.GetBytes(seen, `content.#(type=="tool_use").id`).String(), "content": "ok",
						}}},
					}}
				} else {
					message := gjson.GetBytes(seen, "choices.0.message")
					next = map[string]any{"model": "m", "messages": []any{
						map[string]any{"role": "user", "content": "read"},
						message.Value(),
						map[string]any{"role": "tool", "tool_call_id": message.Get("tool_calls.0.id").String(), "content": "ok"},
					}}
				}
				out := upstreamRequest(t, client, target, mustJSON(t, next))
				requireToolSteps(t, []toolStep{call(id, "Read", "{}"), result(id, "ok")}, toolSteps(t, responsesProtocol, out))
			})
		}
	}
}

// TestToolSchema_NamespaceLowering flattens Codex namespaces for upstreams
// without them and gives Codex its namespace back in the reply.
func TestToolSchema_NamespaceLowering(t *testing.T) {
	request := []byte(`{"model":"m","input":"file it","tools":[{"type":"namespace","name":"mcp__github","description":"GitHub",
		"tools":[{"type":"function","name":"create_issue","description":"Create","parameters":{"type":"object","properties":{"title":{"type":"string"}}}}]}]}`)
	const flat = "mcp__github__create_issue"

	tests := []struct {
		target   upstream
		namePath string
		schema   string
		reply    string
	}{
		{
			target: claude("claude-sonnet-4-5"), namePath: "tools.0.name", schema: "tools.0.input_schema.properties.title.type",
			reply: `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1},
				"content":[{"type":"tool_use","id":"call_1","name":"mcp__github__create_issue","input":{"title":"x"}}]}`,
		},
		{
			target: gptChat("gpt-5.4"), namePath: "tools.0.function.name", schema: "tools.0.function.parameters.properties.title.type",
			reply: `{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-5.4","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,
				"tool_calls":[{"id":"call_1","type":"function","function":{"name":"mcp__github__create_issue","arguments":"{\"title\":\"x\"}"}}]}}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.target.protocol), func(t *testing.T) {
			out := upstreamRequest(t, responsesProtocol, tt.target, request)
			require.Equal(t, flat, gjson.GetBytes(out, tt.namePath).String(), string(out))
			require.Equal(t, "string", gjson.GetBytes(out, tt.schema).String())

			item := gjson.GetBytes(clientResponse(t, responsesProtocol, tt.target, request, []byte(tt.reply)), `output.#(type=="function_call")`)
			require.Equal(t, "mcp__github", item.Get("namespace").String(), item.Raw)
			require.Equal(t, "create_issue", item.Get("name").String())
			require.Equal(t, "call_1", item.Get("call_id").String())
			require.JSONEq(t, `{"title":"x"}`, item.Get("arguments").String())
		})
	}
}

// TestToolSchema_ToolChoiceTranslation spells the four choices in each protocol.
func TestToolSchema_ToolChoiceTranslation(t *testing.T) {
	choices := []struct {
		name string
		wire map[protocol.ProtocolID]string
	}{
		{"auto", map[protocol.ProtocolID]string{messagesProtocol: `{"type":"auto"}`, responsesProtocol: `"auto"`, chatProtocol: `"auto"`}},
		{"required", map[protocol.ProtocolID]string{messagesProtocol: `{"type":"any"}`, responsesProtocol: `"required"`, chatProtocol: `"required"`}},
		{"none", map[protocol.ProtocolID]string{messagesProtocol: `{"type":"none"}`, responsesProtocol: `"none"`, chatProtocol: `"none"`}},
		{"specific", map[protocol.ProtocolID]string{
			messagesProtocol: `{"type":"tool","name":"Read"}`, responsesProtocol: `{"type":"function","name":"Read"}`, chatProtocol: `{"type":"function","function":{"name":"Read"}}`,
		}},
	}
	for _, choice := range choices {
		for client, from := range choice.wire {
			for target, to := range choice.wire {
				if client == target {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s to %s", choice.name, client, target), func(t *testing.T) {
					out := upstreamRequest(t, client, defaultUpstream(target), toolRequest(client, from))
					require.JSONEq(t, to, gjson.GetBytes(out, "tool_choice").Raw, string(out))
				})
			}
		}
	}

	t.Run("gemini modes", func(t *testing.T) {
		for choice, mode := range map[string]string{`"auto"`: "AUTO", `"required"`: "ANY", `"none"`: "NONE"} {
			out := upstreamRequest(t, chatProtocol, gemini("gemini-2.5-pro"), toolRequest(chatProtocol, choice))
			require.Equal(t, mode, gjson.GetBytes(out, "toolConfig.functionCallingConfig.mode").String(), string(out))
		}
		out := upstreamRequest(t, chatProtocol, gemini("gemini-2.5-pro"), toolRequest(chatProtocol, `{"type":"function","function":{"name":"Read"}}`))
		require.JSONEq(t, `{"mode":"ANY","allowedFunctionNames":["Read"]}`, gjson.GetBytes(out, "toolConfig.functionCallingConfig").Raw)
	})
}

// TestToolSchema_MediaResults keeps the picture a tool returned, whether or not
// the target protocol allows media inside a tool result.
func TestToolSchema_MediaResults(t *testing.T) {
	fromMessages := []byte(`{"model":"m","max_tokens":1024,"messages":[
		{"role":"user","content":"take a screenshot"},
		{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"screenshot","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":[
			{"type":"text","text":"captured"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngData + `"}}]}]}]}`)
	fromResponses := []byte(`{"model":"m","input":[
		{"type":"message","role":"user","content":"take a screenshot"},
		{"type":"function_call","call_id":"call_1","name":"screenshot","arguments":"{}"},
		{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"captured"},{"type":"input_image","image_url":"` + pngURI + `"}]}]}`)

	// Chat allows only text in a tool message, so its picture moves to a user
	// message and the result says so.
	const moved = "captured\n[Tool output media moved to the following user message]"
	tests := []struct {
		name      string
		client    protocol.ProtocolID
		target    upstream
		body      []byte
		text      string
		imagePath string
		image     string
	}{
		{"messages to responses", messagesProtocol, gpt("gpt-5.4"), fromMessages, "captured", `input.#(type=="function_call_output").output.#(type=="input_image").image_url`, pngURI},
		{"messages to chat", messagesProtocol, gptChat("gpt-5.4"), fromMessages, moved, `messages.@reverse.0.content.#(type=="image_url").image_url.url`, pngURI},
		{"responses to messages", responsesProtocol, claude("claude-sonnet-4-5"), fromResponses, "captured", `messages.2.content.#(type=="tool_result").content.#(type=="image").source.data`, pngData},
		{"responses to chat", responsesProtocol, gptChat("gpt-5.4"), fromResponses, moved, `messages.@reverse.0.content.#(type=="image_url").image_url.url`, pngURI},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := upstreamRequest(t, tt.client, tt.target, tt.body)
			requireToolSteps(t, []toolStep{call("call_1", "screenshot", "{}"), result("call_1", tt.text)}, toolSteps(t, tt.target.protocol, out))
			require.Equal(t, tt.image, gjson.GetBytes(out, tt.imagePath).String(), string(out))
		})
	}
}

// TestToolSchema_DisableParallelToolUse covers bug 3: the client's limit of one
// call per turn was replaced by parallel_tool_calls=true.
func TestToolSchema_DisableParallelToolUse(t *testing.T) {
	for _, target := range []upstream{gpt("gpt-5.4"), gptChat("gpt-5.4")} {
		for _, choice := range []string{`{"type":"auto","disable_parallel_tool_use":true}`, `{"type":"any","disable_parallel_tool_use":true}`, `{"type":"tool","name":"Read","disable_parallel_tool_use":true}`} {
			t.Run(fmt.Sprintf("messages to %s/%s", target.protocol, gjson.Get(choice, "type")), func(t *testing.T) {
				parallel := gjson.GetBytes(upstreamRequest(t, messagesProtocol, target, toolRequest(messagesProtocol, choice)), "parallel_tool_calls")
				require.True(t, parallel.Exists())
				require.False(t, parallel.Bool())
			})
		}
		t.Run(fmt.Sprintf("messages to %s/unset", target.protocol), func(t *testing.T) {
			out := upstreamRequest(t, messagesProtocol, target, toolRequest(messagesProtocol, `{"type":"auto"}`))
			require.True(t, gjson.GetBytes(out, "parallel_tool_calls").Bool(), "Anthropic allows parallel calls by default")
		})
	}
	for _, client := range []protocol.ProtocolID{responsesProtocol, chatProtocol} {
		t.Run(fmt.Sprintf("%s to messages", client), func(t *testing.T) {
			body := toolRequest(client, `"auto"`)
			body = append(body[:len(body)-1], `,"parallel_tool_calls":false}`...)
			choice := gjson.GetBytes(upstreamRequest(t, client, claude("claude-sonnet-4-5"), body), "tool_choice")
			require.JSONEq(t, `{"type":"auto","disable_parallel_tool_use":true}`, choice.Raw)
		})
	}
}

// TestToolSchema_ParallelCallsInterleave covers bug 5: the first call was closed
// with empty input as soon as the second one opened.
func TestToolSchema_ParallelCallsInterleave(t *testing.T) {
	const (
		argumentsA = `{"file_path":"/work/a \"b\".txt","note":"naïve 日本"}`
		argumentsB = `{"title":"bravo"}`
	)
	delta := func(calls string) string {
		return `{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[{"index":0,"delta":{"tool_calls":[` + calls + `]}}]}`
	}
	payloads := []string{
		delta(`{"index":0,"id":"call_a","type":"function","function":{"name":"Read","arguments":""}}`),
		delta(`{"index":1,"id":"call_b","type":"function","function":{"name":"create_issue","arguments":""}}`),
	}
	partsA, partsB := fragments(argumentsA, 5), fragments(argumentsB, 5)
	for i := range max(len(partsA), len(partsB)) {
		if i < len(partsA) {
			payloads = append(payloads, delta(`{"index":0,"function":{"arguments":`+string(mustJSON(t, partsA[i]))+`}}`))
		}
		if i < len(partsB) {
			payloads = append(payloads, delta(`{"index":1,"function":{"arguments":`+string(mustJSON(t, partsB[i]))+`}}`))
		}
	}
	payloads = append(payloads, `{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
	upstreamFrames := append(dataFrames(payloads...), sse.Frame{Data: []byte("[DONE]")})
	want := []toolStep{call("call_a", "Read", argumentsA), call("call_b", "create_issue", argumentsB)}

	t.Run("messages client", func(t *testing.T) {
		frames, summary := clientStream(t, messagesProtocol, gptChat("gpt-5.4"), upstreamFrames, nil)
		requireGrammar(t, messagesProtocol, frames, false)
		require.Equal(t, ir.FinishToolCalls, summary.Finish.Reason)

		var got []toolStep
		open := -1
		for _, frame := range frames {
			data := gjson.ParseBytes(frame.Data)
			switch data.Get("type").String() {
			case "content_block_start":
				require.Equal(t, -1, open, "one block may be open at a time")
				open = int(data.Get("index").Int())
				got = append(got, call(data.Get("content_block.id").String(), data.Get("content_block.name").String(), ""))
			case "content_block_delta":
				require.EqualValues(t, open, data.Get("index").Int(), "a delta must belong to the open block")
				got[len(got)-1].value += data.Get("delta.partial_json").String()
			case "content_block_stop":
				require.EqualValues(t, open, data.Get("index").Int())
				open = -1
			}
		}
		require.Equal(t, want, got, "each call keeps its exact arguments")
	})

	t.Run("responses client", func(t *testing.T) {
		frames, _ := clientStream(t, responsesProtocol, gptChat("gpt-5.4"), upstreamFrames, nil)
		requireGrammar(t, responsesProtocol, frames, false)
		var got []toolStep
		for _, item := range gjson.GetBytes(frames[len(frames)-1].Data, `response.output.#(type=="function_call")#`).Array() {
			got = append(got, call(item.Get("call_id").String(), item.Get("name").String(), item.Get("arguments").String()))
		}
		require.Equal(t, want, got)
	})
}

// fragments splits s into pieces of n runes, so escapes and wide characters
// cross frame borders.
func fragments(s string, n int) []string {
	runes := []rune(s)
	var out []string
	for len(runes) > n {
		out = append(out, string(runes[:n]))
		runes = runes[n:]
	}
	return append(out, string(runes))
}
