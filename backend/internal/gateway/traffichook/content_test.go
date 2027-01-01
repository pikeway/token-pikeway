package traffichook

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// content_test.go checks which changes an extension may make to gateway content.

// TestCheckRequestKeepsRoutingFields accepts changed content and refuses fields
// that permissions, prices, or transport depend on.
func TestCheckRequestKeepsRoutingFields(t *testing.T) {
	original := []byte(`{"type":"response.create","model":"gpt-5","stream":true,"input":"secret"}`)
	changed := []byte(`{"type":"response.create","model":"gpt-5","stream":true,"input":"[redacted]","store":false}`)
	result, err := CheckRequest(original, changed)
	require.NoError(t, err)
	require.Equal(t, changed, result)
	for name, replacement := range map[string]string{
		"other model":     `{"type":"response.create","model":"gpt-5-pro","stream":true}`,
		"removed model":   `{"type":"response.create","stream":true}`,
		"other stream":    `{"type":"response.create","model":"gpt-5","stream":false}`,
		"stream as text":  `{"type":"response.create","model":"gpt-5","stream":"true"}`,
		"other type":      `{"type":"response.cancel","model":"gpt-5","stream":true}`,
		"repeated model":  `{"type":"response.create","model":"gpt-5","stream":true,"model":"gpt-5-pro"}`,
		"escaped model":   `{"type":"response.create","model":"gpt-5","stream":true,"model":"gpt-5-pro"}`,
		"not an object":   `["gpt-5"]`,
		"invalid JSON":    `{"model":"gpt-5"`,
		"trailing object": `{"type":"response.create","model":"gpt-5","stream":true}{}`,
	} {
		_, err := CheckRequest(original, []byte(replacement))
		require.Error(t, err, name)
	}
}

// TestChecksRestoreUsage shows the client the usage that the upstream reported
// in every protocol, whatever an extension returned.
func TestChecksRestoreUsage(t *testing.T) {
	for name, test := range map[string]struct{ original, replacement, want string }{
		"changed": {
			`{"id":"a","usage":{"input_tokens":5}}`, `{"id":"b","usage":{"input_tokens":1}}`,
			`{"id":"b","usage":{"input_tokens":5}}`,
		},
		"removed": {
			`{"usageMetadata":{"totalTokenCount":5}}`, `{"candidates":[]}`,
			`{"candidates":[],"usageMetadata":{"totalTokenCount":5}}`,
		},
		"invented": {`{"id":"a"}`, `{"id":"a","usage":{"input_tokens":1}}`, `{"id":"a"}`},
		"nested": {
			`{"type":"response.completed","response":{"usage":{"output_tokens":7}}}`,
			`{"type":"response.completed","response":{"id":"x","usage":{"output_tokens":1},"usage":{"output_tokens":2}}}`,
			`{"type":"response.completed","response":{"id":"x","usage":{"output_tokens":7}}}`,
		},
	} {
		response, err := CheckResponse([]byte(test.original), []byte(test.replacement))
		require.NoError(t, err, name)
		require.JSONEq(t, test.want, string(response), name)
		require.NotContains(t, string(response), `:1}`, name)
		event, err := CheckEvent([]byte(test.original), []byte(test.replacement))
		require.NoError(t, err, name)
		require.JSONEq(t, test.want, string(event), name)
	}
}

// TestCheckEventProtectsOutcome allows dropped content and keeps events that
// end a stream or report usage.
func TestCheckEventProtectsOutcome(t *testing.T) {
	result, err := CheckEvent([]byte(`{"type":"response.output_text.delta","delta":"x"}`), nil)
	require.NoError(t, err)
	require.Nil(t, result)
	for _, event := range []string{
		`{"type":"response.completed","response":{}}`,
		`{"type":"message_stop"}`,
		`{"event_type":"interaction.completed"}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"candidates":[{"finishReason":"STOP"}]}`,
		`{"choices":[],"usage":{"total_tokens":3}}`,
	} {
		_, err := CheckEvent([]byte(event), nil)
		require.Error(t, err, event)
	}
	_, err = CheckEvent([]byte(`{"type":"response.output_text.delta"}`), []byte(`{"type":"response.completed"}`))
	require.Error(t, err)
	_, err = CheckEvent([]byte(`{"event_type":"step.delta"}`), []byte(`{"event_type":"interaction.completed"}`))
	require.Error(t, err)
}
