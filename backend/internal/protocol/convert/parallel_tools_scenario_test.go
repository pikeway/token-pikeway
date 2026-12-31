package convert

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// interleavedToolReplies holds one reply per upstream protocol with two calls.
// Their argument fragments alternate where the protocol allows it.
var interleavedToolReplies = map[protocol.ProtocolID][]string{
	protocol.ProtocolOpenAIChatCompletions: {
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"f","arguments":""}}]}}]}`,
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"x\""}}]}}]}`,
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"g","arguments":"{\"y\""}}]}}]}`,
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":":1}"}}]}}]}`,
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":":2}"}}]}}]}`,
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`[DONE]`,
	},
	protocol.ProtocolOpenAIResponses: {
		`{"type":"response.created","response":{"id":"resp_1","model":"m","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_a","type":"function_call","call_id":"call_a","name":"f","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_a","delta":"{\"x\""}`,
		`{"type":"response.output_item.added","output_index":1,"item":{"id":"fc_b","type":"function_call","call_id":"call_b","name":"g","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","output_index":1,"item_id":"fc_b","delta":"{\"y\":2}"}`,
		`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_a","delta":":1}"}`,
		`{"type":"response.output_item.done","output_index":1,"item":{"id":"fc_b","type":"function_call","call_id":"call_b","name":"g","arguments":"{\"y\":2}"}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_a","type":"function_call","call_id":"call_a","name":"f","arguments":"{\"x\":1}"}}`,
		`{"type":"response.completed","response":{"id":"resp_1","model":"m","status":"completed","output":[{"id":"fc_a","type":"function_call","call_id":"call_a","name":"f","arguments":"{\"x\":1}"},{"id":"fc_b","type":"function_call","call_id":"call_b","name":"g","arguments":"{\"y\":2}"}]}}`,
	},
	protocol.ProtocolAnthropicMessages: {
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_a","name":"f","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"x\""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":":1}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_b","name":"g","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"y\":2}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}`,
		`{"type":"message_stop"}`,
	},
}

// parallel_tools_scenario_test.go covers parallel tool calls across exchange.go,
// stream.go, buffer.go and the request and stream codecs: the request switch that
// forbids them, and replies whose calls arrive interleaved.

// TestParallelToolSwitchCrossesProtocols checks that forbidding parallel calls
// survives conversion, including for clients that send no tool_choice.
func TestParallelToolSwitchCrossesProtocols(t *testing.T) {
	const chat, responses, messages = protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAIResponses, protocol.ProtocolAnthropicMessages
	const schema = `{"type":"object","properties":{}}`
	messagesBody := func(choice string) string {
		return `{"model":"m","max_tokens":2048,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"f","input_schema":` + schema + `}],"tool_choice":` + choice + `}`
	}
	for _, tc := range []struct {
		name             string
		client, upstream protocol.ProtocolID
		body, path, want string
	}{
		{"messages auto to chat", messages, chat, messagesBody(`{"type":"auto","disable_parallel_tool_use":true}`), "parallel_tool_calls", "false"},
		{"messages any to chat", messages, chat, messagesBody(`{"type":"any","disable_parallel_tool_use":true}`), "parallel_tool_calls", "false"},
		{"messages auto to responses", messages, responses, messagesBody(`{"type":"auto","disable_parallel_tool_use":true}`), "parallel_tool_calls", "false"},
		{"messages tool to responses", messages, responses, messagesBody(`{"type":"tool","name":"f","disable_parallel_tool_use":true}`), "parallel_tool_calls", "false"},
		{"messages default to responses", messages, responses, messagesBody(`{"type":"auto"}`), "parallel_tool_calls", "true"},
		{"chat without choice to messages", chat, messages, `{"model":"m","parallel_tool_calls":false,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":` + schema + `}}]}`, "tool_choice", `{"type":"auto","disable_parallel_tool_use":true}`},
		{"responses without choice to messages", responses, messages, `{"model":"m","parallel_tool_calls":false,"input":"hi","tools":[{"type":"function","name":"f","parameters":` + schema + `}]}`, "tool_choice", `{"type":"auto","disable_parallel_tool_use":true}`},
		{"no tools to messages", responses, messages, `{"model":"m","parallel_tool_calls":false,"input":"hi"}`, "tool_choice", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exchange, err := NewExchange([]byte(tc.body), Options{Route: Route{Client: tc.client, Upstream: tc.upstream}})
			require.NoError(t, err)
			body, err := exchange.UpstreamRequest()
			require.NoError(t, err)
			require.Equal(t, tc.want, gjson.GetBytes(body, tc.path).Raw, string(body))
		})
	}
}

// TestParallelToolCallsKeepTheirInputs streams two calls and requires each to
// end with its own accumulated input, in streamed and in buffered delivery. A
// first call closed with {} makes clients run a tool without its arguments.
func TestParallelToolCallsKeepTheirInputs(t *testing.T) {
	requests := map[protocol.ProtocolID]string{
		protocol.ProtocolOpenAIChatCompletions: `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f"}},{"type":"function","function":{"name":"g"}}]}`,
		protocol.ProtocolOpenAIResponses:       `{"model":"m","stream":true,"input":"hi","tools":[{"type":"function","name":"f","parameters":{"type":"object"}},{"type":"function","name":"g","parameters":{"type":"object"}}]}`,
		protocol.ProtocolAnthropicMessages:     `{"model":"m","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"f","input_schema":{"type":"object"}},{"name":"g","input_schema":{"type":"object"}}]}`,
	}
	want := map[string]string{"f": `{"x":1}`, "g": `{"y":2}`}
	for upstream, payloads := range interleavedToolReplies {
		for client, request := range requests {
			t.Run(string(upstream)+" to "+string(client), func(t *testing.T) {
				newExchange := func() *Exchange {
					exchange, err := NewExchange([]byte(request), Options{Route: Route{Client: client, Upstream: upstream}, Runtime: ir.DefaultRuntime()})
					require.NoError(t, err)
					return exchange
				}
				frame := func(payload string) sse.Frame {
					return sse.Frame{Event: gjson.Get(payload, "type").String(), Data: []byte(payload)}
				}

				stream := newExchange().Stream()
				var frames []sse.Frame
				for _, payload := range payloads {
					out, err := stream.Write(frame(payload))
					require.NoError(t, err)
					frames = append(frames, out...)
				}
				out, err := stream.Close(nil)
				require.NoError(t, err)
				require.Equal(t, want, streamedToolInputs(t, client, append(frames, out...)))

				buffer := newExchange().Buffer()
				for _, payload := range payloads {
					require.NoError(t, buffer.Write(frame(payload)))
				}
				body, err := buffer.Close(nil)
				require.NoError(t, err)
				require.True(t, json.Valid(body))
				require.Equal(t, want, bufferedToolInputs(client, body))
			})
		}
	}
}

// streamedToolInputs assembles tool inputs the way a streaming client does.
func streamedToolInputs(t *testing.T, client protocol.ProtocolID, frames []sse.Frame) map[string]string {
	t.Helper()
	names, inputs := map[string]string{}, map[string]*strings.Builder{}
	add := func(key, name, fragment string) {
		if name != "" {
			names[key] = name
			inputs[key] = &strings.Builder{}
		}
		require.NotNil(t, inputs[key], "fragment for unknown call %s", key)
		_, _ = inputs[key].WriteString(fragment)
	}
	for _, f := range frames {
		event := gjson.ParseBytes(f.Data)
		switch client {
		case protocol.ProtocolOpenAIChatCompletions:
			for _, call := range event.Get("choices.0.delta.tool_calls").Array() {
				add(call.Get("index").Raw, call.Get("function.name").String(), call.Get("function.arguments").String())
			}
		case protocol.ProtocolOpenAIResponses:
			switch event.Get("type").String() {
			case "response.output_item.added":
				add(event.Get("output_index").Raw, event.Get("item.name").String(), "")
			case "response.function_call_arguments.delta":
				add(event.Get("output_index").Raw, "", event.Get("delta").String())
			case "response.function_call_arguments.done":
				require.Equal(t, inputs[event.Get("output_index").Raw].String(), event.Get("arguments").String())
			}
		default:
			switch event.Get("type").String() {
			case "content_block_start":
				add(event.Get("index").Raw, event.Get("content_block.name").String(), "")
			case "content_block_delta":
				add(event.Get("index").Raw, "", event.Get("delta.partial_json").String())
			}
		}
	}
	result := map[string]string{}
	for key, name := range names {
		result[name] = inputs[key].String()
	}
	return result
}

// bufferedToolInputs reads tool inputs from one complete client reply.
func bufferedToolInputs(client protocol.ProtocolID, body []byte) map[string]string {
	list, name, input := "content", "name", "input"
	switch client {
	case protocol.ProtocolOpenAIChatCompletions:
		list, name, input = "choices.0.message.tool_calls", "function.name", "function.arguments"
	case protocol.ProtocolOpenAIResponses:
		list, input = "output", "arguments"
	}
	result := map[string]string{}
	for _, call := range gjson.GetBytes(body, list).Array() {
		result[call.Get(name).String()] = call.Get(input).String()
	}
	return result
}
