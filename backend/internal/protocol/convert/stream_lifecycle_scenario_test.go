package convert

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// stream_lifecycle_scenario_test.go covers the stream decoders that registry.go
// binds to each upstream protocol, together with protocol/sse and
// protocol/ir/validate.go. Every decoder must keep the stream invariants when the
// wire misbehaves: frames split at any byte, usage without content, a connection
// cut after any frame, tool calls with broken arguments, and a cancelled request.

// geminiToolReply is a Gemini stream with two calls, which arrive complete.
var geminiToolReply = []string{
	`{"responseId":"r","modelVersion":"m","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"on it"}]}}]}`,
	`{"responseId":"r","candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"f","args":{"x":1}}}]}}]}`,
	`{"responseId":"r","candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"g","args":{"y":2}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7}}`,
}

// lifecycleReplies returns one complete reply per text upstream.
func lifecycleReplies() map[protocol.ProtocolID][]string {
	replies := map[protocol.ProtocolID][]string{protocol.ProtocolGeminiGenerateContent: geminiToolReply}
	maps.Copy(replies, interleavedToolReplies)
	return replies
}

// lifecycleFrames turns payloads into SSE frames with their event names.
func lifecycleFrames(payloads []string) []sse.Frame {
	frames := make([]sse.Frame, 0, len(payloads))
	for _, payload := range payloads {
		frames = append(frames, sse.Frame{Event: gjson.Get(payload, "type").String(), Data: []byte(payload)})
	}
	return frames
}

// decodeLifecycle decodes frames and closes the decoder with cause.
func decodeLifecycle(t *testing.T, upstream protocol.ProtocolID, frames []sse.Frame, cause error) []ir.Event {
	t.Helper()
	decoder, err := NewStreamDecoder(upstream)
	require.NoError(t, err)
	var events []ir.Event
	for _, frame := range frames {
		decoded, err := decoder.Decode(frame)
		require.NoError(t, err)
		events = append(events, decoded...)
	}
	events = append(events, decoder.Close(cause)...)
	require.NoError(t, ir.ValidateStream(events))
	return events
}

// TestStreamSurvivesFrameSplits requires that the way the network cuts the
// bytes does not change the decoded events.
func TestStreamSurvivesFrameSplits(t *testing.T) {
	for upstream, payloads := range lifecycleReplies() {
		t.Run(string(upstream), func(t *testing.T) {
			frames := lifecycleFrames(payloads)
			var wire []byte
			for _, frame := range frames {
				wire = sse.Append(wire, frame)
			}
			reader := sse.NewReader(iotest.OneByteReader(bytes.NewReader(wire)))
			var split []sse.Frame
			for reader.Scan() {
				frame := reader.Frame()
				frame.Data = bytes.Clone(frame.Data)
				split = append(split, frame)
			}
			require.NoError(t, reader.Err())
			require.Equal(t, decodeLifecycle(t, upstream, frames, nil), decodeLifecycle(t, upstream, split, nil))
		})
	}
}

// TestStreamCutShortNeverLooksComplete cuts every reply after each frame, by
// end of file, transport error, and cancellation. Unless the upstream already
// finished, the stream must end with an error, and no open call may pass as a
// complete one.
func TestStreamCutShortNeverLooksComplete(t *testing.T) {
	for upstream, payloads := range lifecycleReplies() {
		frames := lifecycleFrames(payloads)
		for _, cause := range []error{nil, io.ErrUnexpectedEOF, context.Canceled} {
			for kept := range frames {
				events := decodeLifecycle(t, upstream, frames[:kept], cause)
				last := events[len(events)-1]
				if last.Kind == ir.EventResponseEnd {
					// Chat and Messages state why the model stopped before their
					// closing frame, so a clean end without that frame is complete.
					require.Contains(t, []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages}, upstream, "%d frames, cause %v", kept, cause)
					require.Equal(t, len(frames)-1, kept)
					require.NoError(t, cause)
					continue
				}
				require.Equal(t, ir.EventError, last.Kind, "%s: %d frames, cause %v", upstream, kept, cause)
				if errors.Is(cause, context.Canceled) {
					continue
				}
				require.NotEmpty(t, last.Err.Message)
			}
		}
	}
}

// TestStreamUsageOnly accepts a reply that reports usage and no content.
func TestStreamUsageOnly(t *testing.T) {
	for upstream, payloads := range map[protocol.ProtocolID][]string{
		protocol.ProtocolOpenAIChatCompletions: {
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`{"id":"c","model":"m","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":0,"total_tokens":5}}`,
			`[DONE]`,
		},
		protocol.ProtocolOpenAIResponses: {
			`{"type":"response.created","response":{"id":"r","model":"m","status":"in_progress","output":[]}}`,
			`{"type":"response.completed","response":{"id":"r","model":"m","status":"completed","output":[],"usage":{"input_tokens":5,"output_tokens":0,"total_tokens":5}}}`,
		},
		protocol.ProtocolAnthropicMessages: {
			`{"type":"message_start","message":{"id":"r","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":5,"output_tokens":0}}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`,
			`{"type":"message_stop"}`,
		},
		protocol.ProtocolGeminiGenerateContent: {
			`{"responseId":"r","modelVersion":"m","candidates":[{"index":0,"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"totalTokenCount":5}}`,
		},
	} {
		t.Run(string(upstream), func(t *testing.T) {
			events := decodeLifecycle(t, upstream, lifecycleFrames(payloads), nil)
			require.Equal(t, ir.EventResponseEnd, events[len(events)-1].Kind)
			var usage *ir.Usage
			for _, event := range events {
				require.NotContains(t, []ir.EventKind{ir.EventPartStart, ir.EventPartDelta}, event.Kind)
				if event.Kind == ir.EventUsage {
					usage = event.Usage
				}
			}
			require.NotNil(t, usage)
			require.True(t, usage.HasObservedTokens())
		})
	}
}

// TestStreamRejectsBrokenToolArguments requires an error, not a normal finish,
// when the upstream finishes a call whose arguments are not complete JSON.
func TestStreamRejectsBrokenToolArguments(t *testing.T) {
	for upstream, payloads := range map[protocol.ProtocolID][]string{
		protocol.ProtocolOpenAIChatCompletions: {
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"f","arguments":"{\"x\":"}}]}}]}`,
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`[DONE]`,
		},
		protocol.ProtocolOpenAIResponses: {
			`{"type":"response.created","response":{"id":"r","model":"m","status":"in_progress","output":[]}}`,
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_a","type":"function_call","call_id":"call_a","name":"f","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_a","delta":"{\"x\":"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_a","type":"function_call","call_id":"call_a","name":"f","arguments":"{\"x\":"}}`,
			`{"type":"response.completed","response":{"id":"r","model":"m","status":"completed","output":[]}}`,
		},
		protocol.ProtocolAnthropicMessages: {
			`{"type":"message_start","message":{"id":"r","type":"message","role":"assistant","model":"m","content":[]}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_a","name":"f","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"x\":"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
			`{"type":"message_stop"}`,
		},
	} {
		t.Run(string(upstream), func(t *testing.T) {
			events := decodeLifecycle(t, upstream, lifecycleFrames(payloads), nil)
			require.Equal(t, ir.EventError, events[len(events)-1].Kind)
			incomplete := false
			for _, event := range events {
				if event.Kind == ir.EventPartEnd && event.Part.Kind == ir.PartToolCall {
					incomplete = event.Part.Call.Incomplete
				}
			}
			require.True(t, incomplete)
		})
	}
}
