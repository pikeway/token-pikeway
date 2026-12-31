package anthropic

import (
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
	wire "github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

var (
	benchmarkEventSink any
	benchStringSink    string
)

type fixedChunkReader struct {
	data []byte
	size int
}

// stream_test.go covers stream.go forwarded-event fast paths and usage accounting.

func TestInspectAnthropicStreamEvent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		eventName string
		data      string
	}{
		{"text delta", "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello  世界"}}`},
		{"empty keepalive delta", "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":""}}`},
		{"partial json delta", "content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"a\":"}}`},
		{"ping", "ping", `{"type":"ping"}`},
		{"message_stop", "message_stop", `{"type":"message_stop"}`},
		{"error type", "content_block_delta", `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`},
		{"message_start cached alias", "message_start", `{"type":"message_start","message":{"model":"claude-x","usage":{"input_tokens":10,"cached_tokens":4}}}`},
		{"message_delta usage", "message_delta", `{"type":"message_delta","usage":{"output_tokens":9}}`},
		{"block start tool", "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t1","name":"sessions_run"}}`},
		{"block stop", "content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"done sentinel", "", `[DONE]`},
		{"missing event type", "custom", `{"foo":"bar"}`},
		{"non string type", "custom", `{"type":123}`},
		{"duplicate type keys", "custom", `{"type":"content_block_delta","type":"message_start","usage":{"output_tokens":2}}`},
		{"escaped type key", "content_block_delta", `{"\u0074ype":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}`},
		{"malformed json", "content_block_delta", `{"type":"content_block_delta","delta":{"text":"hi"`},
		{"root array", "", `[1,2,3]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, obs, needsMap := inspectAnthropicStreamEvent(tc.data)
			require.Equal(t, wire.ObserveEvent(tc.data), obs, "observation must match wire.ObserveEvent")
			if tc.name == "duplicate type keys" || tc.name == "non string type" || tc.name == "malformed json" || tc.name == "root array" {
				require.True(t, needsMap)
			}
		})
	}
}

// legacyAnthropicMapTransform mirrors the previous map-decode presentation
// logic verbatim for differential comparison of forwarded event payloads.
func legacyAnthropicMapTransform(eventName, dataLine, originalModel, mappedModel string, needModelReplace bool) (string, string, *wire.SseUsagePatch, bool, error) {
	if eventName == "error" || gjson.Get(dataLine, "type").String() == "error" {
		return "", dataLine, nil, false, &StreamErrorEventError{RawData: dataLine}
	}
	eventType := gjson.Get(dataLine, "type").String()
	kind := eventType
	if kind == "" {
		kind = eventName
	}
	if dataLine == "" || kind == "ping" || kind == "heartbeat" || kind == "keepalive" {
		return "", "", nil, false, nil
	}
	if dataLine == "[DONE]" {
		return formatAnthropicStreamBlock(eventName, dataLine), dataLine, nil, true, nil
	}
	var event map[string]any
	if err := json.Unmarshal([]byte(dataLine), &event); err != nil {
		return formatAnthropicStreamBlock(eventName, dataLine), dataLine, nil, false, nil
	}
	eventType, _ = event["type"].(string)
	if eventName == "" {
		eventName = eventType
	}
	eventChanged := false
	if eventType == "message_start" {
		if msg, ok := event["message"].(map[string]any); ok {
			if u, ok := msg["usage"].(map[string]any); ok {
				eventChanged = ReconcileCachedTokens(u) || eventChanged
			}
		}
	}
	if eventType == "message_delta" {
		if u, ok := event["usage"].(map[string]any); ok {
			eventChanged = ReconcileCachedTokens(u) || eventChanged
		}
	}
	if needModelReplace {
		if msg, ok := event["message"].(map[string]any); ok {
			if model, ok := msg["model"].(string); ok && model == mappedModel {
				msg["model"] = originalModel
				eventChanged = true
			}
		}
	}
	patch := wire.ExtractSSEUsagePatch(event)
	terminal := StreamEventIsTerminal(eventName, dataLine)
	if !eventChanged {
		return formatAnthropicStreamBlock(eventName, dataLine), dataLine, patch, terminal, nil
	}
	newData, err := json.Marshal(event)
	if err != nil {
		return formatAnthropicStreamBlock(eventName, dataLine), dataLine, patch, terminal, nil
	}
	return formatAnthropicStreamBlock(eventName, string(newData)), string(newData), patch, terminal, nil
}

// fastAnthropicEventTransform runs the map-free decision predicate and
// presentation path used by StreamResponse without the surrounding IO loop.
func fastAnthropicEventTransform(eventName, dataLine, originalModel, mappedModel string, needModelReplace bool) (block string, outData string, patch *wire.SseUsagePatch, observation wire.Observation, skip bool, terminal bool, err error) {
	typeStr, obs, needsMap := inspectAnthropicStreamEvent(dataLine)
	if eventName == "error" || typeStr == "error" {
		return "", dataLine, nil, obs, false, false, &StreamErrorEventError{RawData: dataLine}
	}
	kind := typeStr
	if kind == "" {
		kind = eventName
	}
	if dataLine == "" || kind == "ping" || kind == "heartbeat" || kind == "keepalive" {
		return "", "", nil, obs, true, false, nil
	}
	if dataLine == "[DONE]" {
		return formatAnthropicStreamBlock(eventName, dataLine), dataLine, nil, obs, false, true, nil
	}
	if eventName != "" && !needsMap && typeStr != "message_start" && typeStr != "message_delta" &&
		(!needModelReplace || !anthropicStreamHasRootKey(dataLine, "message")) {
		return formatAnthropicStreamBlock(eventName, dataLine), dataLine, nil, obs, false, strings.EqualFold(eventName, "message_stop") || typeStr == "message_stop", nil
	}
	return "", "", nil, obs, false, false, nil
}

func TestStreamResponseFastPathMatchesLegacyEventTransform(t *testing.T) {
	t.Parallel()
	payloads := []string{
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"你好  a  b"}}`,
		`{"delta":{"text":"escaped \" \\ \n \u0041"},"type":"content_block_delta","index":3}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"k\":1}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"ping"}`,
		`{"type":"message_stop"}`,
		`{"type":"custom","payload":{"usage":{"input_tokens":99}}}`,
		`{"type":"message_start","message":{"model":"mapped-model","usage":{"input_tokens":10,"cached_tokens":4,"output_tokens":1}}}`,
		`{"type":"message_delta","usage":{"output_tokens":12,"cached_tokens":3,"cache_read_input_tokens":0}}`,
		`{"message":{"model":"mapped-model"},"type":"content_block_start"}`,
		`{"message":{"model":"other"},"type":"custom"}`,
		`{"type":"content_block_delta","type":"message_start","usage":{"output_tokens":2}}`,
		`{"type":7,"usage":{"output_tokens":2}}`,
		`{"\u0074ype":"content_block_delta","delta":{"text":"ok"}}`,
		`{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`,
		`[DONE]`,
		`{"type":"content_block_delta","delta":`,
		`[1,2,3]`,
	}
	eventNames := []string{"content_block_delta", "", "ping", "message_stop", "message_delta", "custom"}
	fastEngaged, fastTotal := 0, 0
	for _, data := range payloads {
		for _, eventName := range eventNames {
			for _, modelReplace := range []bool{false, true} {
				fastTotal++
				wantBlock, wantData, wantPatch, wantTerm, legacyErr := legacyAnthropicMapTransform(eventName, data, "orig-model", "mapped-model", modelReplace)
				gotBlock, gotData, gotPatch, _, skip, gotTerm, gotErr := fastAnthropicEventTransform(eventName, data, "orig-model", "mapped-model", modelReplace)
				if gotErr != nil {
					require.Equal(t, legacyErr, gotErr)
					continue
				}
				require.NoError(t, legacyErr)
				if skip {
					require.Equal(t, "", wantBlock, "heartbeat skip must match legacy block, data=%s", data)
					continue
				}
				_, _, needsMap := inspectAnthropicStreamEvent(data)
				engaged := eventName != "" && !needsMap && data != "[DONE]"
				if engaged && data != "[DONE]" {
					et, _, _ := inspectAnthropicStreamEvent(data)
					if et == "message_start" || et == "message_delta" || (modelReplace && anthropicStreamHasRootKey(data, "message")) {
						engaged = false
					}
				}
				if engaged {
					fastEngaged++
					require.Equal(t, wantBlock, gotBlock, "event=%s data=%s", eventName, data)
					require.Equal(t, wantData, gotData)
					require.Equal(t, wantPatch, gotPatch)
					require.Equal(t, wantTerm, gotTerm)
				}
			}
		}
	}
	require.Positive(t, fastEngaged)
	require.Greater(t, fastTotal, fastEngaged)
}

func TestStreamResponseFastPathEndToEnd(t *testing.T) {
	t.Parallel()
	rw := &ToolNameRewrite{Reverse: map[string]string{"analyze_ali": "real_tool"}, ReverseOrdered: [][2]string{{"analyze_ali", "real_tool"}}}
	sse := strings.Join([]string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m1","model":"mapped-model","usage":{"input_tokens":7,"output_tokens":0}}}` + "\n\n",
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n",
		`event: content_block_delta` + "\n" + `data: {"delta":{"text":"你好  keep  spaces","type":"text_delta"},"type":"content_block_delta","index":0}` + "\n\n",
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":""}}` + "\n\n",
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n",
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu1","name":"analyze_ali","input":{}}}` + "\n\n",
		`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":19}}` + "\n\n",
		`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
	}, "")

	sink := &anthropicConvertedTestSink{}
	out := upstream.NewOutputContext(sink)
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(sse))}
	res, err := StreamResponse(t.Context(), resp, out, StreamOptions{
		ToolNames: rw,
	}, time.Now(), "orig-model", "mapped-model", false)
	require.NoError(t, err)
	require.Equal(t, 7, res.Usage.InputTokens)
	require.Equal(t, 19, res.Usage.OutputTokens)

	got := sink.buf.String()
	require.Contains(t, got, `data: {"delta":{"text":"你好  keep  spaces","type":"text_delta"},"type":"content_block_delta","index":0}`+"\n\n", "fast path must forward delta bytes verbatim")
	require.Contains(t, got, `"model":"orig-model"`, "model replacement still applies on message_start")
	require.Contains(t, got, `"name":"real_tool"`, "tool alias restoration applies to content_block_start")
	require.Contains(t, got, `"type":"message_stop"`)
}

func TestStreamResponseFastPathErrorAndChunkBoundaries(t *testing.T) {
	t.Parallel()
	for _, chunkSize := range []int{1, 2, 7, 64, 4096} {
		t.Run(fmt.Sprintf("chunk=%d", chunkSize), func(t *testing.T) {
			t.Parallel()
			var sb strings.Builder
			_, _ = sb.WriteString("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"m\",\"usage\":{\"input_tokens\":3}}}\n\n")
			for i := range 20 {
				_, _ = fmt.Fprintf(&sb, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"chunk %d 转义 \\\"x\\\"\"}}\n\n", i)
			}
			full := sb.String()
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(&fixedChunkReader{data: []byte(full), size: chunkSize})}
			sink := &anthropicConvertedTestSink{}
			res, err := StreamResponse(t.Context(), resp, upstream.NewOutputContext(sink), StreamOptions{}, time.Now(), "m", "m", false)
			// Unterminated stream lacks message_stop terminal evidence.
			require.Error(t, err)
			require.Equal(t, 3, res.Usage.InputTokens)
			for i := range 20 {
				require.Contains(t, sink.buf.String(), fmt.Sprintf(`"text":"chunk %d 转义 \"x\""`, i))
			}
		})
	}

	t.Run("error event aborts", func(t *testing.T) {
		t.Parallel()
		sse := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n" +
			"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"busy\"}}\n\n"
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(sse))}
		_, err := StreamResponse(t.Context(), resp, upstream.NewOutputContext(&anthropicConvertedTestSink{}), StreamOptions{}, time.Now(), "m", "m", false)
		var streamErr *StreamErrorEventError
		require.ErrorAs(t, err, &streamErr)
	})
}

func (r *fixedChunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.size, len(r.data))
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func TestStreamResponsePassthroughSkipsUsageScanWithoutChangingUsage(t *testing.T) {
	t.Parallel()
	sse := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"m\",\"usage\":{\"input_tokens\":25,\"cache_read_input_tokens\":5}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"usage mention\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":6}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

	sink := &anthropicConvertedTestSink{}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(sse))}
	var states int
	res, err := StreamResponsePassthrough(t.Context(), resp, upstream.NewOutputContext(sink), StreamOptions{
		ObserveState: func(*protocol.TokenUsage) { states++ },
	}, time.Now(), "m")
	require.NoError(t, err)
	require.Equal(t, 25, res.Usage.InputTokens)
	require.Equal(t, 5, res.Usage.CacheReadInputTokens)
	require.Equal(t, 6, res.Usage.OutputTokens)
	require.Equal(t, sse, sink.buf.String())
	require.Equal(t, 4, states, "ObserveState must still run for every data line")
}

func BenchmarkAnthropicStreamEventMapSkip(b *testing.B) {
	delta := `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"The quick brown fox jumps over the lazy dog 你好"}}`
	b.Run("legacy_map_decode", func(b *testing.B) {
		b.ReportAllocs()
		var patch *wire.SseUsagePatch
		for b.Loop() {
			var event map[string]any
			if err := json.Unmarshal([]byte(delta), &event); err != nil {
				b.Fatal(err)
			}
			patch = wire.ExtractSSEUsagePatch(event)
			_ = StreamEventIsTerminal("content_block_delta", delta)
			_ = wire.ObserveEvent(delta)
			restored := RestoreToolNamesInMessagesPayload([]byte(delta), nil)
			benchStringSink = string(restored)
		}
		benchmarkEventSink = patch
	})
	b.Run("fast_predicate_and_string_restore", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, obs, needsMap := inspectAnthropicStreamEvent(delta)
			_ = obs
			if !needsMap {
				block := formatAnthropicStreamBlock("content_block_delta", delta)
				restored := RestoreToolNamesInMessagesPayloadString(block, nil)
				benchStringSink = restored
			}
		}
	})
}

func BenchmarkStreamResponsePassthroughLargeDeltas(b *testing.B) {
	var sb strings.Builder
	_, _ = sb.WriteString("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"m\",\"usage\":{\"input_tokens\":10}}}\n\n")
	for range 500 {
		_, _ = sb.WriteString("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"streaming token payload 0123456789\"}}\n\n")
	}
	_, _ = sb.WriteString("event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":500}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	payload := sb.String()

	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(payload)))
		for b.Loop() {
			sink := &anthropicConvertedTestSink{}
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload))}
			res, err := StreamResponsePassthrough(b.Context(), resp, upstream.NewOutputContext(sink), StreamOptions{}, time.Now(), "m")
			if err != nil {
				b.Fatal(err)
			}
			benchmarkEventSink = res
		}
	})
}
