package harness_regression

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
	"github.com/TokenFlux/TokenRouter/internal/protocol/testkit"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	upstreampkg "github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// harness_streaming_scenario_test.go covers protocol/sse/sse.go,
// protocol/convert/stream.go, protocol/convert/buffer.go, protocol/ir/validate.go
// and the native readers in upstream/anthropic and upstream/openai (capability 12,
// bug 4).

var (
	errClientCanceled = errors.New("client canceled the request")

	// messagesTextStream is a complete Messages stream with cached input tokens.
	messagesTextStream = []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":30,"cache_read_input_tokens":20,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"All good."}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":12}}`,
		`{"type":"message_stop"}`,
	}

	// responsesTextStream is a complete Responses stream with cached input tokens.
	responsesTextStream = []string{
		`{"type":"response.created","response":{"id":"resp_1","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`,
		`{"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"","annotations":[]}}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"All "}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"good."}`,
		`{"type":"response.output_text.done","output_index":0,"content_index":0,"item_id":"msg_1","text":"All good."}`,
		`{"type":"response.content_part.done","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"All good.","annotations":[]}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"All good.","annotations":[]}]}}`,
		`{"type":"response.completed","response":{"id":"resp_1","object":"response","model":"gpt-5.4","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"All good.","annotations":[]}]}],"usage":{"input_tokens":50,"output_tokens":12,"total_tokens":62,"input_tokens_details":{"cached_tokens":20}}}}`,
	}

	// responsesToolStream breaks off inside the arguments of a tool call.
	responsesToolStream = []string{
		`{"type":"response.created","response":{"id":"resp_t","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"Read","arguments":"","status":"in_progress"}}`,
		`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_1","delta":"{\"file_path\":"}`,
	}

	// textClients are the clients of a Responses upstream that needs conversion.
	textClients = []protocol.ProtocolID{messagesProtocol, chatProtocol, geminiProtocol}
)

// streamText joins the visible text of a client stream.
func streamText(client protocol.ProtocolID, frames []sse.Frame) string {
	var text strings.Builder
	for _, frame := range frames {
		data := gjson.ParseBytes(frame.Data)
		switch client {
		case messagesProtocol:
			_, _ = text.WriteString(data.Get("delta.text").String())
		case responsesProtocol:
			if data.Get("type").String() == "response.output_text.delta" {
				_, _ = text.WriteString(data.Get("delta").String())
			}
		case chatProtocol:
			_, _ = text.WriteString(data.Get("choices.0.delta.content").String())
		default:
			_, _ = text.WriteString(data.Get("candidates.0.content.parts.0.text").String())
		}
	}
	return text.String()
}

// finishReason returns how a client stream says it ended.
func finishReason(client protocol.ProtocolID, frames []sse.Frame) string {
	reason := ""
	for _, frame := range frames {
		data := gjson.ParseBytes(frame.Data)
		path := map[protocol.ProtocolID]string{messagesProtocol: "delta.stop_reason", chatProtocol: "choices.0.finish_reason", geminiProtocol: "candidates.0.finishReason"}[client]
		if value := data.Get(path).String(); value != "" {
			reason = value
		}
	}
	return reason
}

// TestStreamLifecycle_FrameSplitting feeds the same bytes in every chunk size,
// since proxies cut SSE at arbitrary points.
func TestStreamLifecycle_FrameSplitting(t *testing.T) {
	want := []sse.Frame{
		{Event: "delta", Data: []byte(`{"text":"naïve 日本"}`)},
		{Data: []byte("line one\nline two")},
		{Data: []byte("[DONE]")},
	}
	for name, wire := range map[string]string{
		"lf":   "event: delta\ndata: {\"text\":\"naïve 日本\"}\n\n: keep-alive\n\ndata: line one\ndata: line two\n\ndata: [DONE]\n\n",
		"crlf": "event: delta\r\ndata: {\"text\":\"naïve 日本\"}\r\n\r\n: keep-alive\r\n\r\ndata: line one\r\ndata: line two\r\n\r\ndata: [DONE]\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			for size := 1; size <= len(wire); size++ {
				decoder := sse.NewDecoder(sse.ReaderOptions{})
				var got []sse.Frame
				for rest := wire; rest != ""; {
					n := min(size, len(rest))
					require.NoError(t, decoder.Feed([]byte(rest[:n]), func(frame sse.Frame) { got = append(got, frame) }))
					rest = rest[n:]
				}
				require.Equal(t, want, got, "chunk size %d", size)
			}
		})
	}
	t.Run("frame above the limit", func(t *testing.T) {
		decoder := sse.NewDecoder(sse.ReaderOptions{MaxFrameBytes: 16})
		var got []sse.Frame
		err := decoder.Feed([]byte("data: "+strings.Repeat("x", 64)+"\n\ndata: ok\n\n"), func(frame sse.Frame) { got = append(got, frame) })
		require.ErrorIs(t, err, sse.ErrFrameTooLarge)
		require.Equal(t, []sse.Frame{{Data: []byte("ok")}}, got, "the next frame is still readable")
	})
}

// TestStreamLifecycle_UsageOnlyEvent keeps usage that arrives without content.
func TestStreamLifecycle_UsageOnlyEvent(t *testing.T) {
	// Chat upstreams send usage in a last chunk without choices.
	chunks := append(dataFrames(
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-5.4","choices":[],"usage":{"prompt_tokens":50,"completion_tokens":12,"total_tokens":62,"prompt_tokens_details":{"cached_tokens":20}}}`,
	), sse.Frame{Data: []byte("[DONE]")})

	t.Run("messages client", func(t *testing.T) {
		frames, summary := clientStream(t, messagesProtocol, gptChat("gpt-5.4"), chunks, nil)
		requireGrammar(t, messagesProtocol, frames, false)
		require.Equal(t, "ok", streamText(messagesProtocol, frames))
		final := gjson.ParseBytes(frames[len(frames)-2].Data)
		require.Equal(t, "message_delta", final.Get("type").String())
		require.JSONEq(t, `[30,12,20]`, final.Get("[usage.input_tokens,usage.output_tokens,usage.cache_read_input_tokens]").Raw, "Anthropic counts cached tokens apart")
		require.NotNil(t, summary.Usage)
		require.EqualValues(t, 12, summary.Usage.Output)
	})
	t.Run("responses client", func(t *testing.T) {
		frames, _ := clientStream(t, responsesProtocol, gptChat("gpt-5.4"), chunks, nil)
		requireGrammar(t, responsesProtocol, frames, false)
		final := gjson.ParseBytes(frames[len(frames)-1].Data)
		require.Equal(t, "response.completed", final.Get("type").String())
		require.JSONEq(t, `[50,12,20]`, final.Get("response.[usage.input_tokens,usage.output_tokens,usage.input_tokens_details.cached_tokens]").Raw)
	})
	t.Run("no content at all", func(t *testing.T) {
		events := dataFrames(responsesTextStream[0],
			`{"type":"response.completed","response":{"id":"resp_1","object":"response","model":"gpt-5.4","status":"completed","output":[],"usage":{"input_tokens":11,"output_tokens":3,"total_tokens":14}}}`)
		for _, client := range textClients {
			t.Run(string(client), func(t *testing.T) {
				frames, summary := clientStream(t, client, gpt("gpt-5.4"), events, nil)
				requireGrammar(t, client, frames, false)
				require.Empty(t, streamText(client, frames))
				require.False(t, summary.HasContent)
				require.True(t, summary.Terminated)
				require.EqualValues(t, 11, summary.Usage.Input)
				require.EqualValues(t, 3, summary.Usage.Output)
			})
		}
	})
}

// TestStreamLifecycle_Truncation never lets a broken stream look complete.
func TestStreamLifecycle_Truncation(t *testing.T) {
	partial := dataFrames(responsesTextStream[:5]...)
	for name, cause := range map[string]error{
		"connection reset":             errors.New("connection reset by peer"),
		"end without a terminal event": nil,
	} {
		for _, client := range textClients {
			t.Run(fmt.Sprintf("%s/%s", name, client), func(t *testing.T) {
				frames, summary := clientStream(t, client, gpt("gpt-5.4"), partial, cause)
				requireGrammar(t, client, frames, true)
				require.Equal(t, "All good.", streamText(client, frames), "text already sent is kept")
				require.NotNil(t, summary.Err)
				require.NotContains(t, []string{"end_turn", "stop", "STOP"}, finishReason(client, frames))
				require.NotEmpty(t, testkit.ValidateStreamGrammar(client, frames, testkit.GrammarOptions{}), "a strict client must notice the truncation")
			})
		}
	}
	t.Run("length limit is a normal end", func(t *testing.T) {
		events := dataFrames(append(append([]string(nil), responsesTextStream[:8]...),
			`{"type":"response.incomplete","response":{"id":"resp_1","object":"response","model":"gpt-5.4","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[],"usage":{"input_tokens":30,"output_tokens":128,"total_tokens":158}}}`)...)
		for client, reason := range map[protocol.ProtocolID]string{messagesProtocol: "max_tokens", chatProtocol: "length", geminiProtocol: "MAX_TOKENS"} {
			t.Run(string(client), func(t *testing.T) {
				frames, summary := clientStream(t, client, gpt("gpt-5.4"), events, nil)
				requireGrammar(t, client, frames, false)
				require.Equal(t, reason, finishReason(client, frames))
				require.Nil(t, summary.Err)
			})
		}
	})
}

// TestStreamLifecycle_IncompleteTool stops a client from running a tool call
// whose arguments never finished.
func TestStreamLifecycle_IncompleteTool(t *testing.T) {
	for _, client := range textClients {
		t.Run(string(client), func(t *testing.T) {
			frames, summary := clientStream(t, client, gpt("gpt-5.4"), dataFrames(responsesToolStream...), errors.New("connection reset by peer"))
			requireGrammar(t, client, frames, true)
			require.NotNil(t, summary.Err)
			require.NotContains(t, []string{"tool_use", "tool_calls", "STOP"}, finishReason(client, frames))
		})
	}
	t.Run("the part is marked incomplete", func(t *testing.T) {
		decoder, err := convert.NewStreamDecoder(responsesProtocol)
		require.NoError(t, err)
		var events []ir.Event
		for _, frame := range dataFrames(responsesToolStream...) {
			decoded, err := decoder.Decode(frame)
			require.NoError(t, err)
			events = append(events, decoded...)
		}
		events = append(events, decoder.Close(errors.New("connection reset by peer"))...)
		require.NoError(t, ir.ValidateStream(events))
		end := events[len(events)-2]
		require.Equal(t, ir.EventPartEnd, end.Kind)
		require.True(t, end.Part.Call.Incomplete)
		require.Equal(t, ir.EventError, events[len(events)-1].Kind)
	})
}

// TestStreamLifecycle_CancelContract keeps billing data after the client left
// and emits nothing once a stream is closed.
func TestStreamLifecycle_CancelContract(t *testing.T) {
	open := func(t *testing.T, client protocol.ProtocolID) *convert.Stream {
		exchange, err := newExchange(t, client, gpt("gpt-5.4"), minimalRequest(client, true))
		require.NoError(t, err)
		return exchange.Stream()
	}
	for _, client := range textClients {
		t.Run(string(client)+"/usage is drained", func(t *testing.T) {
			stream := open(t, client)
			events := dataFrames(responsesTextStream...)
			for _, frame := range events[:4] {
				_, err := stream.Write(frame)
				require.NoError(t, err)
			}
			for _, frame := range events[4:] {
				require.NoError(t, stream.Drain(frame))
			}
			summary := stream.Summary()
			require.True(t, summary.Terminated)
			require.Nil(t, summary.Err)
			require.EqualValues(t, 30, summary.Usage.Input)
			require.EqualValues(t, 20, summary.Usage.CacheRead)
			require.EqualValues(t, 12, summary.Usage.Output)
		})
		t.Run(string(client)+"/closed stream is silent", func(t *testing.T) {
			stream := open(t, client)
			events := dataFrames(responsesTextStream...)
			for _, frame := range events[:4] {
				_, err := stream.Write(frame)
				require.NoError(t, err)
			}
			_, err := stream.Close(errClientCanceled)
			require.NoError(t, err)
			require.NotNil(t, stream.Summary().Err)

			late, err := stream.Write(events[4])
			require.NoError(t, err)
			require.Empty(t, late)
			again, err := stream.Close(nil)
			require.NoError(t, err)
			require.Empty(t, again)
		})
	}
}

// TestStreamLifecycle_NonStreamReturnsJSON covers bug 4: a client that did not
// ask for a stream got the raw SSE text of a streaming upstream.
func TestStreamLifecycle_NonStreamReturnsJSON(t *testing.T) {
	paths := map[protocol.ProtocolID][2]string{
		messagesProtocol:  {"content.0.text", "stop_reason"},
		responsesProtocol: {"output.0.content.0.text", "status"},
		chatProtocol:      {"choices.0.message.content", "choices.0.finish_reason"},
		geminiProtocol:    {"candidates.0.content.parts.0.text", "candidates.0.finishReason"},
	}
	reasons := map[protocol.ProtocolID]string{messagesProtocol: "end_turn", responsesProtocol: "completed", chatProtocol: "stop", geminiProtocol: "STOP"}
	sources := map[string]struct {
		target upstream
		frames []sse.Frame
	}{
		"responses upstream": {gpt("gpt-5.4"), dataFrames(responsesTextStream...)},
		"messages upstream":  {claude("claude-sonnet-4-5"), dataFrames(messagesTextStream...)},
	}
	for name, source := range sources {
		for _, client := range textProtocols {
			if client == source.target.protocol {
				continue
			}
			t.Run(fmt.Sprintf("%s/%s client", name, client), func(t *testing.T) {
				exchange, err := newExchange(t, client, source.target, minimalRequest(client, false))
				require.NoError(t, err)
				request, err := exchange.UpstreamRequest()
				require.NoError(t, err)
				require.True(t, gjson.GetBytes(request, "stream").Bool(), "the gateway streams from this upstream")

				buffer := exchange.Buffer()
				for _, frame := range source.frames {
					require.NoError(t, buffer.Write(frame))
				}
				out, err := buffer.Close(nil)
				require.NoError(t, err)
				require.True(t, json.Valid(out), string(out))
				require.NotContains(t, string(out), "data:")
				require.Equal(t, "All good.", gjson.GetBytes(out, paths[client][0]).String(), string(out))
				require.Equal(t, reasons[client], gjson.GetBytes(out, paths[client][1]).String())
			})
		}
	}
	t.Run("a broken stream is an error", func(t *testing.T) {
		exchange, err := newExchange(t, chatProtocol, gpt("gpt-5.4"), minimalRequest(chatProtocol, false))
		require.NoError(t, err)
		buffer := exchange.Buffer()
		for _, frame := range dataFrames(responsesTextStream[:5]...) {
			require.NoError(t, buffer.Write(frame))
		}
		out, err := buffer.Close(errors.New("connection reset by peer"))
		require.Error(t, err)
		require.Empty(t, out)
	})

	// Without a conversion the upstream's body reaches the client. Some relays
	// stream although the request said stream=false.
	chatChunks := []string{
		`{"id":"c1","object":"chat.completion.chunk","created":1766966400,"model":"gpt-5.4","choices":[{"index":0,"delta":{"role":"assistant","content":"All "}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1766966400,"model":"gpt-5.4","choices":[{"index":0,"delta":{"content":"good."}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1766966400,"model":"gpt-5.4","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`,
		`[DONE]`,
	}
	for _, native := range []struct {
		client protocol.ProtocolID
		stream []string
		cut    int // events delivered before the connection ends early
	}{{messagesProtocol, messagesTextStream, 3}, {chatProtocol, chatChunks, 2}} {
		t.Run("native/"+string(native.client), func(t *testing.T) {
			reply, contentType, err := readNative(t, native.client, native.stream)
			require.NoError(t, err)
			require.Contains(t, contentType, "application/json")
			require.True(t, json.Valid([]byte(reply)), reply)
			require.Equal(t, "All good.", gjson.Get(reply, paths[native.client][0]).String(), reply)
			require.Equal(t, reasons[native.client], gjson.Get(reply, paths[native.client][1]).String())
		})
		t.Run("native cut short/"+string(native.client), func(t *testing.T) {
			reply, _, err := readNative(t, native.client, native.stream[:native.cut])
			require.Error(t, err, "half an answer must not look finished")
			require.Empty(t, reply)
		})
	}
}

// readNative reads a streamed reply to a buffered request whose client speaks
// the upstream's protocol. It returns what the client received.
func readNative(t *testing.T, client protocol.ProtocolID, events []string) (body, contentType string, err error) {
	t.Helper()
	c, recorder := newErrorContext(t)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(frameText(dataFrames(events...)))),
	}
	sink := gatewayhttp.ResponseSink{Writer: c.Writer}
	if client == messagesProtocol {
		_, err = anthropic.NonStreamResponse(t.Context(), resp, upstreampkg.NewOutputContext(sink), anthropic.ResponseOptions{
			ReadBody:    io.ReadAll,
			InvalidJSON: func(_ context.Context, _ *http.Response, _ []byte, err error) error { return err },
		}, "", "")
	} else {
		output := &gatewayexchange.OpenAIResponseOutput{Options: gatewayexchange.OpenAIResponseOptions{Configured: true, ReadLimit: 1 << 20}}
		target := gatewayprovider.NewExecutionProvider(&provider.Record{ID: 1, Platform: "openai", Type: "apikey"})
		options := output.RawOptions(c, resp, target, clientModel, "gpt-5.4", nil, gatewayhttp.WriteForwardChatError)
		_, err = openai.ReadRawChatBuffered(upstreampkg.NewDeferredOutputContext(sink), resp, options, clientModel, "gpt-5.4", nil, time.Now())
	}
	return recorder.Body.String(), recorder.Header().Get("Content-Type"), err
}

// TestStreamLifecycle_SevenInvariants breaks each invariant of ir.ValidateStream
// once and checks that production decoders satisfy all of them.
func TestStreamLifecycle_SevenInvariants(t *testing.T) {
	start := ir.Event{Kind: ir.EventResponseStart, Response: &ir.ResponseMeta{ID: "r"}}
	textStart := func(index int) ir.Event {
		return ir.Event{Kind: ir.EventPartStart, Index: index, Part: &ir.Part{Kind: ir.PartText}}
	}
	textDelta := func(index int, text string) ir.Event {
		return ir.Event{Kind: ir.EventPartDelta, Index: index, Delta: &ir.Delta{Text: text}}
	}
	textEnd := func(index int, text string) ir.Event {
		return ir.Event{Kind: ir.EventPartEnd, Index: index, Part: &ir.Part{Kind: ir.PartText, Text: text}}
	}
	usage := func(input, output int64) ir.Event {
		return ir.Event{Kind: ir.EventUsage, Usage: &ir.Usage{Input: input, Output: output}}
	}
	end := ir.Event{Kind: ir.EventResponseEnd, Finish: &ir.Finish{Reason: ir.FinishStop}}
	failure := ir.Event{Kind: ir.EventError, Err: &ir.StreamError{Message: "broken"}}

	tests := []struct {
		name    string
		events  []ir.Event
		wantErr string // empty for valid streams
	}{
		{"valid", []ir.Event{start, textStart(0), textDelta(0, "a"), textEnd(0, "a"), textStart(1), textEnd(1, ""), usage(1, 1), end}, ""},
		{"valid error end", []ir.Event{start, textStart(0), textEnd(0, ""), failure}, ""},
		{"1 starts with response_start", []ir.Event{textStart(0), textEnd(0, ""), end}, "first event must be response_start"},
		{"1 has one response_start", []ir.Event{start, start, end}, "duplicate response_start"},
		{"2 indices are sequential", []ir.Event{start, textStart(1), textEnd(1, ""), end}, "part_start index = 1, want 0"},
		{"3 one part is open", []ir.Event{start, textStart(0), textStart(1)}, "while part 0 is still open"},
		{"4 deltas fit the open part", []ir.Event{start, textStart(0), {Kind: ir.EventPartDelta, Index: 0, Delta: &ir.Delta{Arguments: "{}"}}}, "events[2]"},
		{"4 deltas need an open part", []ir.Event{start, textDelta(0, "a")}, "with no open part"},
		{"5 part_end holds the whole part", []ir.Event{start, textStart(0), textDelta(0, "abc"), textEnd(0, "ab"), end}, "events[3]"},
		{"6 usage never shrinks", []ir.Event{start, usage(5, 5), usage(0, 5), end}, "events[2]"},
		{"7 has a terminal event", []ir.Event{start}, "without terminal"},
		{"7 closes parts first", []ir.Event{start, textStart(0), end}, "response_end while part 0 is still open"},
		{"7 ends once", []ir.Event{start, end, end}, "after terminal event"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ir.ValidateStream(tt.events)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}

	for _, proto := range textProtocols {
		fixtures, err := testkit.WireFixtures(proto, testkit.FixtureStream)
		require.NoError(t, err)
		require.NotEmpty(t, fixtures)
		for _, fixture := range fixtures {
			t.Run(fmt.Sprintf("%s/%s", proto, fixture.Scenario), func(t *testing.T) {
				frames, err := fixture.Frames()
				require.NoError(t, err)
				decoder, err := convert.NewStreamDecoder(proto)
				require.NoError(t, err)
				var events []ir.Event
				for _, frame := range frames {
					decoded, err := decoder.Decode(frame)
					require.NoError(t, err)
					events = append(events, decoded...)
				}
				require.NoError(t, ir.ValidateStream(append(events, decoder.Close(nil)...)))
			})
		}
	}
}
