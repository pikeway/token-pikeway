package interactions

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// replay sends upstream events through both stream codecs and returns the
// client's data lines.
func replay(t *testing.T, events ...string) []string {
	t.Helper()
	decoder, encoder := NewStreamDecoder(), NewStreamEncoder(ir.ClientView{Model: "alias"})
	var lines []string
	emit := func(events []ir.Event) {
		for _, event := range events {
			frames, _, err := encoder.Encode(event)
			require.NoError(t, err)
			for _, frame := range frames {
				lines = append(lines, string(frame.Data))
			}
		}
	}
	for _, event := range events {
		decoded, err := decoder.Decode(sse.Frame{Data: []byte(event)})
		require.NoError(t, err)
		emit(decoded)
	}
	emit(decoder.Close(nil))
	return lines
}

// TestStreamRoundTrip replays a tool turn whose steps also start with content.
func TestStreamRoundTrip(t *testing.T) {
	lines := replay(t,
		`{"event_type":"interaction.created","interaction":{"id":"v1_a","object":"interaction","status":"in_progress","model":"gemini-4-pro","created":"2026-12-31T10:00:00Z"}}`,
		`{"event_type":"interaction.status_update","interaction_id":"v1_a","status":"in_progress"}`,
		`{"event_type":"step.start","index":0,"step":{"type":"thought"}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"why"}}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"thought_signature","signature":"SIG"}}`,
		`{"event_type":"step.stop","index":0,"usage":{"total_input_tokens":10,"total_thought_tokens":4}}`,
		`{"event_type":"step.start","index":1,"step":{"type":"model_output","content":[{"type":"text","text":"He"}]}}`,
		`{"event_type":"step.delta","index":1,"delta":{"type":"text","text":"llo"}}`,
		`{"event_type":"step.stop","index":1}`,
		`{"event_type":"step.start","index":2,"step":{"type":"function_call","id":"c1","name":"lookup","arguments":{}}}`,
		`{"event_type":"step.delta","index":2,"delta":{"type":"arguments_delta","arguments":"{\"q\":"}}`,
		`{"event_type":"step.delta","index":2,"delta":{"type":"arguments_delta","arguments":"1}"}}`,
		`{"event_type":"step.stop","index":2}`,
		`{"event_type":"step.start","index":3,"step":{"type":"function_call","id":"c2","name":"now","arguments":{}}}`,
		`{"event_type":"step.stop","index":3}`,
		`{"event_type":"interaction.completed","interaction":{"id":"v1_a","status":"requires_action","usage":{"total_tokens":19,"total_input_tokens":10,"total_output_tokens":5,"total_thought_tokens":4}}}`,
		`[DONE]`,
	)
	require.Equal(t, []string{
		`{"interaction":{"id":"v1_a","object":"interaction","status":"in_progress","model":"alias","created":"2026-12-31T10:00:00Z"},"event_type":"interaction.created"}`,
		`{"interaction_id":"v1_a","status":"in_progress","event_type":"interaction.status_update"}`,
		`{"index":0,"step":{"type":"thought"},"event_type":"step.start"}`,
		`{"index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"why"}},"event_type":"step.delta"}`,
		`{"index":0,"delta":{"type":"thought_signature","signature":"SIG"},"event_type":"step.delta"}`,
		`{"index":0,"event_type":"step.stop"}`,
		`{"index":1,"step":{"type":"model_output"},"event_type":"step.start"}`,
		`{"index":1,"delta":{"type":"text","text":"He"},"event_type":"step.delta"}`,
		`{"index":1,"delta":{"type":"text","text":"llo"},"event_type":"step.delta"}`,
		`{"index":1,"event_type":"step.stop"}`,
		`{"index":2,"step":{"type":"function_call","id":"c1","name":"lookup","arguments":{}},"event_type":"step.start"}`,
		`{"index":2,"delta":{"type":"arguments_delta","arguments":"{\"q\":"},"event_type":"step.delta"}`,
		`{"index":2,"delta":{"type":"arguments_delta","arguments":"1}"},"event_type":"step.delta"}`,
		`{"index":2,"event_type":"step.stop"}`,
		`{"index":3,"step":{"type":"function_call","id":"c2","name":"now","arguments":{}},"event_type":"step.start"}`,
		`{"index":3,"delta":{"type":"arguments_delta","arguments":"{}"},"event_type":"step.delta"}`,
		`{"index":3,"event_type":"step.stop"}`,
	}, lines[:len(lines)-2])
	require.JSONEq(t, `{"event_type":"interaction.completed","interaction":{"id":"v1_a","object":"interaction","status":"requires_action","model":"alias",
		"created":"2026-12-31T10:00:00Z","updated":"2026-12-31T10:00:00Z",
		"usage":{"total_tokens":19,"total_input_tokens":10,"input_tokens_by_modality":[{"modality":"text","tokens":10}],"total_cached_tokens":0,
			"total_output_tokens":5,"output_tokens_by_modality":[{"modality":"text","tokens":5}],"total_tool_use_tokens":0,"total_thought_tokens":4}}}`, lines[len(lines)-2])
	require.Equal(t, "[DONE]", lines[len(lines)-1])
}

// TestStreamImages checks that images keep their place between the text of a step,
// and that a drawing and its preview count as one image while drafts are free.
func TestStreamImages(t *testing.T) {
	events := []string{
		`{"event_type":"interaction.created","interaction":{"id":"v1_a","status":"in_progress","model":"nano-banana-3"}}`,
		`{"index":0,"step":{"type":"thought"},"event_type":"step.start"}`,
		`{"index":0,"delta":{"type":"thought_summary","content":{"type":"image","data":"AA==","mime_type":"image/png"}},"event_type":"step.delta"}`,
		`{"index":0,"event_type":"step.stop"}`,
		`{"index":1,"step":{"type":"model_output"},"event_type":"step.start"}`,
		`{"index":1,"delta":{"type":"text","text":"one"},"event_type":"step.delta"}`,
		`{"index":1,"delta":{"type":"image","mime_type":"image/svg+xml","data":"BB=="},"event_type":"step.delta"}`,
		`{"index":1,"delta":{"type":"image","mime_type":"image/png","data":"CC=="},"event_type":"step.delta"}`,
		`{"index":1,"delta":{"type":"text","text":"two"},"event_type":"step.delta"}`,
		`{"index":1,"event_type":"step.stop"}`,
		`{"index":2,"step":{"type":"model_output"},"event_type":"step.start"}`,
		`{"index":2,"delta":{"type":"image","mime_type":"image/png","data":"DD=="},"event_type":"step.delta"}`,
		`{"index":2,"event_type":"step.stop"}`,
		`{"event_type":"interaction.completed","interaction":{"id":"v1_a","status":"completed"}}`,
	}
	lines := replay(t, events...)
	require.Equal(t, events[1:13], lines[2:len(lines)-2])

	var counter ImageCounter
	var counts []int
	for _, event := range events {
		observed, err := Observe([]byte(event))
		require.NoError(t, err)
		counts = append(counts, counter.Add(observed))
	}
	require.Equal(t, []int{0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 2, 2, 2}, counts)
}

// TestBufferedImages checks that a step with images reaches the client unchanged.
func TestBufferedImages(t *testing.T) {
	steps := `[{"type":"thought","signature":"SIG","summary":[{"type":"text","text":"try"},{"type":"image","data":"AA==","mime_type":"image/png"}]},
		{"type":"model_output","content":[{"type":"text","text":"x"},{"type":"image","data":"BB==","mime_type":"image/svg+xml"},{"type":"image","data":"CC==","mime_type":"image/png"},{"type":"image","data":"DD==","mime_type":"image/png"}]}]`
	payload := []byte(`{"id":"v1_a","status":"completed","model":"nano-banana-3","steps":` + steps + `}`)
	resp, err := DecodeResponse(payload)
	require.NoError(t, err)
	out, _, err := EncodeResponse(resp, ir.ClientView{Model: "alias"})
	require.NoError(t, err)
	require.JSONEq(t, steps, gjson.GetBytes(out, "steps").Raw)

	observed, err := Observe(payload)
	require.NoError(t, err)
	require.True(t, observed.Semantic)
	var counter ImageCounter
	require.Equal(t, 2, counter.Add(observed))
	require.Equal(t, 2, counter.Add(observed), "a repeated reply adds nothing")
}

// TestStreamFailures checks that the client always learns that a turn failed.
func TestStreamFailures(t *testing.T) {
	created := `{"event_type":"interaction.created","interaction":{"id":"v1_a","status":"in_progress","model":"gemini-4-pro"}}`
	for name, test := range map[string]struct{ event, want string }{
		"error event":        {`{"event_type":"error","error":{"code":"service_unavailable","message":"busy"}}`, `"code":"service_unavailable","message":"busy"`},
		"failed interaction": {`{"event_type":"interaction.completed","interaction":{"status":"failed","error":{"message":"broken"}}}`, `"message":"broken"`},
		"cut stream":         {`{"event_type":"step.start","index":0,"step":{"type":"model_output"}}`, `ended before the interaction completed`},
	} {
		t.Run(name, func(t *testing.T) {
			lines := replay(t, created, test.event)
			last := lines[len(lines)-1]
			require.Contains(t, last, `"event_type":"error"`)
			require.Contains(t, last, test.want)
			require.NotContains(t, strings.Join(lines, "\n"), "interaction.completed")
		})
	}
}

// TestObserve checks the facts that billing and failover use.
func TestObserve(t *testing.T) {
	observed, err := Observe([]byte(`{"status":"completed","model":"gemini-4-pro","steps":[{"type":"model_output","content":[{"type":"text","text":"x"}]}],
		"usage":{"total_input_tokens":9,"total_cached_tokens":4,"total_output_tokens":2,"total_thought_tokens":1}}`))
	require.NoError(t, err)
	require.True(t, observed.Completed && observed.Semantic && !observed.Unpriced)
	require.Equal(t, "gemini-4-pro", observed.Model)
	require.Equal(t, []int{5, 4, 3}, []int{observed.Usage.InputTokens, observed.Usage.CacheReadInputTokens, observed.Usage.OutputTokens})

	for payload, semantic := range map[string]bool{
		`{"event_type":"step.start","step":{"type":"model_output"}}`:                                            false,
		`{"event_type":"step.start","step":{"type":"thought"}}`:                                                 false,
		`{"event_type":"step.start","step":{"type":"model_output","content":[{"type":"text","text":"x"}]}}`:     true,
		`{"event_type":"step.start","step":{"type":"function_call","id":"1","name":"f"}}`:                       true,
		`{"event_type":"step.delta","delta":{"type":"text","text":"x"}}`:                                        true,
		`{"event_type":"step.delta","delta":{"type":"thought_summary","content":{"type":"text","text":"why"}}}`: true,
		`{"event_type":"step.delta","delta":{"type":"thought_signature","signature":"SIG"}}`:                    false,
		`{"event_type":"interaction.completed","interaction":{"status":"completed"}}`:                           false,
	} {
		observed, err = Observe([]byte(payload))
		require.NoError(t, err)
		require.Equal(t, semantic, observed.Semantic, payload)
	}

	observed, err = Observe([]byte(`{"event_type":"interaction.completed","interaction":{"status":"completed","usage":{"total_input_tokens":1,"total_tool_use_tokens":8}}}`))
	require.NoError(t, err)
	require.True(t, observed.Completed && observed.Unpriced)

	observed, err = Observe([]byte(`{"event_type":"error","error":{"code":"authentication","message":"no"}}`))
	require.NoError(t, err)
	require.Equal(t, 401, observed.Failure.Status)

	for _, payload := range []string{`{"usage":`, `{"status":"completed","usage":{"total_input_tokens":-1}}`} {
		_, err = Observe([]byte(payload))
		require.Error(t, err)
	}
}
