package convert

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// textCallRequests offer the function read in each client protocol.
var textCallRequests = map[protocol.ProtocolID]string{
	protocol.ProtocolAnthropicMessages:     `{"model":"m","max_tokens":100,"stream":true,"tools":[{"name":"read","input_schema":{"type":"object"}},{"name":"bash","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`,
	protocol.ProtocolOpenAIChatCompletions: `{"model":"m","stream":true,"stream_options":{"include_usage":true},"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}},{"type":"function","function":{"name":"bash","parameters":{"type":"object"}}}],"messages":[{"role":"user","content":"hi"}]}`,
	protocol.ProtocolOpenAIResponses:       `{"model":"m","stream":true,"tools":[{"type":"function","name":"read","parameters":{"type":"object"}},{"type":"function","name":"bash","parameters":{"type":"object"}}],"input":"hi"}`,
	protocol.ProtocolGeminiGenerateContent: `{"tools":[{"functionDeclarations":[{"name":"read"},{"name":"bash"}]}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
}

// textCallUpstream writes a reply with the given text, cut into small pieces, and
// optionally a real call behind it.
func textCallUpstream(upstream protocol.ProtocolID, text, stop, realCall string) []sse.Frame {
	var frames []sse.Frame
	add := func(event, format string, args ...any) {
		frames = append(frames, sse.Frame{Event: event, Data: fmt.Appendf(nil, format, args...)})
	}
	var pieces []string
	for runes := []rune(text); len(runes) > 0; {
		n := min(5, len(runes))
		piece, _ := json.Marshal(string(runes[:n]))
		pieces, runes = append(pieces, string(piece)), runes[n:]
	}
	switch upstream {
	case protocol.ProtocolOpenAIChatCompletions:
		const chunk = `{"id":"c","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`
		for _, piece := range pieces {
			add("", chunk, `{"content":`+piece+`}`, "null")
		}
		if realCall != "" {
			add("", chunk, `{"tool_calls":[{"index":0,"id":"real","type":"function","function":{"name":"`+realCall+`","arguments":"{}"}}]}`, "null")
			stop = "tool_calls"
		}
		add("", chunk, `{}`, `"`+stop+`"`)
		add("", `{"id":"c","object":"chat.completion.chunk","created":1,"model":"up","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
		add("", `[DONE]`)
	case protocol.ProtocolAnthropicMessages:
		add("message_start", `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"up","content":[],"usage":{"input_tokens":3,"output_tokens":0}}}`)
		add("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		for _, piece := range pieces {
			add("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%s}}`, piece)
		}
		add("content_block_stop", `{"type":"content_block_stop","index":0}`)
		stop = map[string]string{"stop": "end_turn", "length": "max_tokens"}[stop]
		if realCall != "" {
			add("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"real","name":%q,"input":{}}}`, realCall)
			add("content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{}"}}`)
			add("content_block_stop", `{"type":"content_block_stop","index":1}`)
			stop = "tool_use"
		}
		add("message_delta", `{"type":"message_delta","delta":{"stop_reason":%q},"usage":{"output_tokens":2}}`, stop)
		add("message_stop", `{"type":"message_stop"}`)
	case protocol.ProtocolOpenAIResponses:
		full, _ := json.Marshal(text)
		message := fmt.Sprintf(`{"type":"message","id":"msg","role":"assistant","status":"completed","content":[{"type":"output_text","text":%s,"annotations":[]}]}`, full)
		add("response.created", `{"type":"response.created","response":{"id":"r","object":"response","status":"in_progress","model":"up","output":[]}}`)
		add("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg","role":"assistant","status":"in_progress","content":[]}}`)
		add("response.content_part.added", `{"type":"response.content_part.added","item_id":"msg","output_index":0,"content_index":0,"part":{"type":"output_text","text":""}}`)
		for _, piece := range pieces {
			add("response.output_text.delta", `{"type":"response.output_text.delta","item_id":"msg","output_index":0,"content_index":0,"delta":%s}`, piece)
		}
		add("response.output_text.done", `{"type":"response.output_text.done","item_id":"msg","output_index":0,"content_index":0,"text":%s}`, full)
		add("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":%s}`, message)
		output := message
		if realCall != "" {
			call := fmt.Sprintf(`{"type":"function_call","id":"fc","call_id":"real","name":%q,"arguments":"{}","status":"completed"}`, realCall)
			add("response.output_item.added", `{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc","call_id":"real","name":%q,"arguments":"","status":"in_progress"}}`, realCall)
			add("response.function_call_arguments.done", `{"type":"response.function_call_arguments.done","item_id":"fc","output_index":1,"arguments":"{}"}`)
			add("response.output_item.done", `{"type":"response.output_item.done","output_index":1,"item":%s}`, call)
			output += "," + call
		}
		status, details := "completed", ""
		if stop == "length" {
			status, details = "incomplete", `"incomplete_details":{"reason":"max_output_tokens"},`
		}
		add("response."+status, `{"type":"response.%s","response":{"id":"r","object":"response","status":%q,%s"model":"up","output":[%s],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}`, status, status, details, output)
	}
	return frames
}

// readReply decodes what the client received.
func readReply(t *testing.T, client protocol.ProtocolID, frames []sse.Frame) *ir.Response {
	t.Helper()
	decoder := upstreamCodecs[client].NewStreamDecoder()
	var reply ir.Accumulator
	for _, frame := range frames {
		events, err := decoder.Decode(frame)
		require.NoError(t, err)
		reply.Add(events...)
	}
	reply.Add(decoder.Close(nil)...)
	require.Nil(t, reply.StreamError())
	return reply.Response()
}

// outline describes a reply as text and calls.
func outline(reply *ir.Response) (out []string) {
	for _, part := range reply.Parts {
		switch part.Kind {
		case ir.PartText:
			if part.Text != "" {
				out = append(out, strings.TrimSpace(part.Text))
			}
		case ir.PartToolCall:
			out = append(out, part.Call.Tool.Name+part.Call.Arguments)
		}
	}
	return append(out, string(reply.Finish.Reason))
}

func TestPikewayTextCalls_EveryConvertedRoute(t *testing.T) {
	const read = `<tool_call>{"name":"read","arguments":{"path":"a"}}</tool_call>`
	for _, tc := range []struct {
		name, text, stop, realCall string
		want                       []string
	}{
		{"call after text", "I will read it.\n" + read, "stop", "", []string{"I will read it.", `read{"path":"a"}`, "tool_calls"}},
		{"only a call", read, "stop", "", []string{`read{"path":"a"}`, "tool_calls"}},
		{"two calls", read + "\n<｜DSML｜invoke name=\"bash\"><｜DSML｜parameter name=\"cmd\" string=\"true\">ls</｜DSML｜parameter></｜DSML｜invoke>", "stop", "", []string{`read{"path":"a"}`, `bash{"cmd":"ls"}`, "tool_calls"}},
		{"plain text", "a < b and <div>", "stop", "", []string{"a < b and <div>", "stop"}},
		{"unknown tool", `see <tool_call>{"name":"rm","arguments":{}}</tool_call>`, "stop", "", []string{`see <tool_call>{"name":"rm","arguments":{}}</tool_call>`, "stop"}},
		{"cut by the limit", "x " + read, "length", "", []string{"x " + read, "length"}},
		{"also really called", "ok " + read, "stop", "read", []string{"ok", "read{}", "tool_calls"}},
		{"only the real call stays", read, "stop", "read", []string{"read{}", "tool_calls"}},
		{"another tool really called", "ok " + read, "stop", "bash", []string{"ok " + read, "bash{}", "tool_calls"}},
	} {
		for client, request := range textCallRequests {
			for _, upstream := range []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses} {
				if client == upstream {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s from %s", tc.name, client, upstream), func(t *testing.T) {
					exchange := func() *Exchange {
						x, err := NewExchange([]byte(request), Options{Route: Route{Client: client, Upstream: upstream}, ClientModel: "m", Runtime: ir.DefaultRuntime()})
						require.NoError(t, err)
						_, err = x.UpstreamRequest()
						require.NoError(t, err)
						return x
					}
					frames := textCallUpstream(upstream, tc.text, tc.stop, tc.realCall)
					want := tc.want
					stream := exchange().Stream()
					var got []sse.Frame
					for _, frame := range frames {
						out, err := stream.Write(frame)
						require.NoError(t, err)
						got = append(got, out...)
					}
					tail, err := stream.Close(nil)
					require.NoError(t, err)
					reply := readReply(t, client, append(got, tail...))
					require.Equal(t, want, outline(reply))
					require.EqualValues(t, 2, stream.Summary().Usage.Output)
					require.Equal(t, strings.HasSuffix(want[len(want)-1], "tool_calls"), stream.Summary().HasToolCall)
					if reply.Usage != nil {
						require.EqualValues(t, 2, reply.Usage.Output)
					}

					buffer := exchange().Buffer()
					for _, frame := range frames {
						require.NoError(t, buffer.Write(frame))
					}
					body, err := buffer.Close(nil)
					require.NoError(t, err)
					buffered, err := upstreamCodecs[client].DecodeResponse(body)
					require.NoError(t, err)
					require.Equal(t, want, outline(buffered))

					if tc.realCall == "" {
						complete, _, err := EncodeResponse(upstream, readReply(t, upstream, frames), ir.ClientView{Model: "up", Runtime: ir.DefaultRuntime()})
						require.NoError(t, err)
						body, err = exchange().Response(complete)
						require.NoError(t, err)
						whole, err := upstreamCodecs[client].DecodeResponse(body)
						require.NoError(t, err)
						require.Equal(t, want, outline(whole))
					}
				})
			}
		}
	}
}

func TestPikewayTextCalls_WithoutTools(t *testing.T) {
	const text = `<tool_call>{"name":"read","arguments":{}}</tool_call>`
	x, err := NewExchange([]byte(`{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"}]}`), Options{Route: Route{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolOpenAIChatCompletions}, ClientModel: "m", Runtime: ir.DefaultRuntime()})
	require.NoError(t, err)
	stream := x.Stream()
	var got []sse.Frame
	for _, frame := range textCallUpstream(protocol.ProtocolOpenAIChatCompletions, text, "stop", "") {
		out, err := stream.Write(frame)
		require.NoError(t, err)
		got = append(got, out...)
	}
	require.Equal(t, []string{text, "stop"}, outline(readReply(t, protocol.ProtocolAnthropicMessages, got)))
}
