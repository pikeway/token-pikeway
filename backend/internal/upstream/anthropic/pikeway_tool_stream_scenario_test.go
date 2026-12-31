package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// pikeway_tool_stream_scenario_test.go covers tool_rewrite.go and response_converted.go
// across native Messages, Chat and Responses, preserving split text and tool arguments.

func TestPikewayToolStreamSplitArguments(t *testing.T) {
	const alias = "mapped_tool_alias"
	const arguments = `{"query":"mapped_tool_alias","unicode":"天气"}`
	rw := &ToolNameRewrite{Reverse: map[string]string{alias: "lookup"}}
	for _, client := range []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAIResponses} {
		for _, streaming := range []bool{false, true} {
			for cut := 1; cut < len(alias); cut++ {
				t.Run(fmt.Sprintf("%s/stream=%t/cut=%d", client, streaming, cut), func(t *testing.T) {
					body := []byte(`{"model":"test-model","messages":[{"role":"user","content":"lookup"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`)
					if client == protocol.ProtocolOpenAIResponses {
						body = []byte(`{"model":"test-model","input":"lookup","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}`)
					}
					ex, err := convert.NewExchange(body, convert.Options{
						Route:       convert.Route{Client: client, Upstream: protocol.ProtocolAnthropicMessages, Dialect: ir.Dialect{Tools: ir.ToolSupportFunction, ToolNameMaxBytes: 128, ReplayScheme: "anthropic"}},
						ClientModel: "test-model", Runtime: ir.DefaultRuntime(),
					})
					require.NoError(t, err)
					_, err = ex.UpstreamRequest()
					require.NoError(t, err)
					var input strings.Builder
					frame := func(kind string, value any) {
						raw, marshalErr := json.Marshal(value)
						require.NoError(t, marshalErr)
						fmt.Fprintf(&input, "event: %s\ndata: %s\n\n", kind, raw)
					}
					frame("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_test", "type": "message", "role": "assistant", "model": "test-model", "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 0}}})
					frame("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
					for _, text := range []string{alias[:cut], alias[cut:]} {
						frame("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]string{"type": "text_delta", "text": text}})
					}
					frame("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
					frame("content_block_start", map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "tool_use", "id": "toolu_test", "name": alias, "input": map[string]any{}}})
					split := len(`{"query":"`) + cut
					for _, partial := range []string{arguments[:split], arguments[split:]} {
						frame("content_block_delta", map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]string{"type": "input_json_delta", "partial_json": partial}})
					}
					frame("content_block_stop", map[string]any{"type": "content_block_stop", "index": 1})
					frame("message_delta", map[string]any{"type": "message_delta", "delta": map[string]string{"stop_reason": "tool_use"}, "usage": map[string]int{"output_tokens": 3}})
					frame("message_stop", map[string]string{"type": "message_stop"})
					sink := &anthropicConvertedTestSink{}
					out := upstream.NewDeferredOutputContext(sink)
					response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(input.String()))}
					options := ConvertedOutputOptions{RestoreToolNames: func(payload []byte) []byte { return RestoreToolNamesInMessagesPayload(payload, rw) }}
					if streaming {
						_, err = ReadConvertedStreaming(context.Background(), response, out, ex, options, "test-model", "test-model", time.Now())
					} else {
						_, err = ReadConvertedBuffered(context.Background(), response, out, ex, options, "test-model", "test-model", time.Now())
					}
					require.NoError(t, err)
					var name, text, args string
					if !streaming {
						if client == protocol.ProtocolOpenAIChatCompletions {
							name = gjson.GetBytes(sink.buf.Bytes(), "choices.0.message.tool_calls.0.function.name").String()
							text = gjson.GetBytes(sink.buf.Bytes(), "choices.0.message.content").String()
							args = gjson.GetBytes(sink.buf.Bytes(), "choices.0.message.tool_calls.0.function.arguments").String()
						} else {
							for _, item := range gjson.GetBytes(sink.buf.Bytes(), "output").Array() {
								if item.Get("type").String() == "function_call" {
									name, args = item.Get("name").String(), item.Get("arguments").String()
								} else if item.Get("type").String() == "message" {
									text += item.Get("content.0.text").String()
								}
							}
						}
					} else {
						for line := range strings.SplitSeq(sink.buf.String(), "\n") {
							data, ok := strings.CutPrefix(line, "data:")
							if !ok || !gjson.Valid(data) {
								continue
							}
							if client == protocol.ProtocolOpenAIChatCompletions {
								name += gjson.Get(data, "choices.0.delta.tool_calls.0.function.name").String()
								text += gjson.Get(data, "choices.0.delta.content").String()
								args += gjson.Get(data, "choices.0.delta.tool_calls.0.function.arguments").String()
							} else {
								switch gjson.Get(data, "type").String() {
								case "response.output_item.added":
									if gjson.Get(data, "item.type").String() == "function_call" {
										name = gjson.Get(data, "item.name").String()
									}
								case "response.output_text.delta":
									text += gjson.Get(data, "delta").String()
								case "response.function_call_arguments.delta":
									args += gjson.Get(data, "delta").String()
								}
							}
						}
					}
					require.Equal(t, "lookup", name)
					require.Equal(t, alias, text)
					require.JSONEq(t, arguments, args)
				})
			}
		}
	}
}

func TestPikewayNativeToolStreamSplitAndTermination(t *testing.T) {
	const alias = "mapped_tool_alias"
	rw := &ToolNameRewrite{Reverse: map[string]string{alias: "lookup"}}
	for _, passthrough := range []bool{false, true} {
		for _, complete := range []bool{false, true} {
			for cut := 1; cut < len(alias); cut++ {
				t.Run(fmt.Sprintf("passthrough=%t/complete=%t/cut=%d", passthrough, complete, cut), func(t *testing.T) {
					var input strings.Builder
					frame := func(kind string, value any) {
						raw, err := json.Marshal(value)
						require.NoError(t, err)
						fmt.Fprintf(&input, "event: %s\ndata: %s\n\n", kind, raw)
					}
					frame("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_native", "type": "message", "role": "assistant", "model": "test-model", "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 0}}})
					frame("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "tool_use", "id": "toolu_native", "name": alias, "input": map[string]any{}}})
					for _, part := range []string{`{"query":"` + alias[:cut], alias[cut:] + `"}`} {
						frame("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]string{"type": "input_json_delta", "partial_json": part}})
					}
					if complete {
						frame("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
						frame("message_delta", map[string]any{"type": "message_delta", "delta": map[string]string{"stop_reason": "tool_use"}, "usage": map[string]int{"output_tokens": 2}})
						frame("message_stop", map[string]string{"type": "message_stop"})
					}
					sink := &anthropicConvertedTestSink{}
					out := upstream.NewOutputContext(sink)
					response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(input.String()))}
					defer func() { require.NoError(t, response.Body.Close()) }()
					options := StreamOptions{ToolNames: rw}
					var err error
					if passthrough {
						_, err = StreamResponsePassthrough(t.Context(), response, out, options, time.Now(), "test-model")
					} else {
						_, err = StreamResponse(t.Context(), response, out, options, time.Now(), "test-model", "test-model", false)
					}
					if complete {
						require.NoError(t, err)
					} else {
						require.Error(t, err)
					}
					var name, args string
					for line := range strings.SplitSeq(sink.buf.String(), "\n") {
						data, ok := strings.CutPrefix(line, "data:")
						if !ok {
							continue
						}
						switch gjson.Get(data, "type").String() {
						case "content_block_start":
							name = gjson.Get(data, "content_block.name").String()
						case "content_block_delta":
							args += gjson.Get(data, "delta.partial_json").String()
						}
					}
					require.Equal(t, "lookup", name)
					require.JSONEq(t, `{"query":"`+alias+`"}`, args)
				})
			}
		}
	}
}
