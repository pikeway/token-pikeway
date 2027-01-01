package upstream

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestReadInteractionsStream checks when an event stream counts as complete, and
// that the last usage survives a stream that fails.
func TestReadInteractionsStream(t *testing.T) {
	const (
		created   = `data: {"event_type":"interaction.created","interaction":{"id":"a","status":"in_progress"}}` + "\n\n"
		text      = `data: {"event_type":"step.delta","index":0,"delta":{"type":"text","text":"hi"}}` + "\n\n"
		stop      = `data: {"event_type":"step.stop","index":0,"usage":{"total_input_tokens":3}}` + "\n\n"
		completed = `data: {"event_type":"interaction.completed","interaction":{"id":"a","status":"completed","usage":{"total_input_tokens":3,"total_output_tokens":2}}}` + "\n\n"
		done      = "event: done\ndata: [DONE]\n\n"
	)
	for name, tc := range map[string]struct {
		body   string // upstream event stream
		kind   string // expected failure class, empty on success
		status int    // expected failure status
		usage  string // last usage kept for billing
	}{
		"complete":            {created + text + stop + completed + done, "", 0, `{"usage":{"total_input_tokens":3,"total_output_tokens":2}}`},
		"no done marker":      {created + text + completed, "", 0, `{"usage":{"total_input_tokens":3,"total_output_tokens":2}}`},
		"heartbeat":           {": ping\n\nevent: ping\ndata: {\"type\":\"ping\"}\n\n" + created + completed + done, "", 0, `{"usage":{"total_input_tokens":3,"total_output_tokens":2}}`},
		"done without result": {created + text + stop + done, "stream_incomplete", 502, `{"usage":{"total_input_tokens":3}}`},
		"cut short":           {created + text + stop, "stream_incomplete", 502, `{"usage":{"total_input_tokens":3}}`},
		"failed interaction":  {created + `data: {"event_type":"interaction.completed","interaction":{"status":"failed","error":{"code":"rate_limit_exceeded","message":"slow"}}}` + "\n\n", "upstream_error", 429, ""},
		"error event":         {created + `data: {"event_type":"error","error":{"code":"service_unavailable","message":"busy"}}` + "\n\n", "upstream_error", 503, ""},
		"invalid JSON":        {"data: {broken}\n\n", "stream_invalid_json", 502, ""},
	} {
		t.Run(name, func(t *testing.T) {
			terminals := 0
			response := &http.Response{Body: io.NopCloser(strings.NewReader(tc.body))}
			result, err := ReadGeminiStream(t.Context(), response, GeminiStreamOptions{Interactions: true}, func(event GeminiStreamEvent) error {
				if event.Terminal {
					terminals++
				}
				return nil
			})
			require.Equal(t, tc.usage, string(result.UsageJSON))
			if tc.kind != "" {
				var failure *GeminiStreamError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, []any{tc.kind, tc.status}, []any{failure.Kind, failure.Status})
				return
			}
			require.NoError(t, err)
			require.True(t, result.Completed)
			require.Equal(t, 1, terminals)
		})
	}
}
