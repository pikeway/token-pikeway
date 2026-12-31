package interactions

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// TestResponseRoundTrip converts a buffered interaction for a client that asked
// for another model name.
func TestResponseRoundTrip(t *testing.T) {
	body := `{"id":"v1_abc","object":"interaction","status":"requires_action","model":"gemini-4-pro","created":"2026-12-31T10:00:00Z","updated":"2026-12-31T10:00:02Z",
		"steps":[
			{"type":"thought","signature":"SIG","summary":[{"type":"text","text":"why"}]},
			{"type":"model_output","content":[{"type":"text","text":"Looking."}]},
			{"type":"function_call","id":"c1","name":"lookup","arguments":{"q":"a"}}],
		"usage":{"total_tokens":150,"total_input_tokens":100,"total_cached_tokens":40,"total_output_tokens":20,"total_thought_tokens":30,"total_tool_use_tokens":0,
			"input_tokens_by_modality":[{"modality":"text","tokens":100}]}}`
	resp, err := DecodeResponse([]byte(body))
	require.NoError(t, err)
	require.Equal(t, ir.FinishToolCalls, resp.Finish.Reason)
	require.Equal(t, &ir.Usage{Input: 60, CacheRead: 40, Output: 50, Reasoning: 30}, resp.Usage)

	out, _, err := EncodeResponse(resp, ir.ClientView{Model: "alias"})
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"v1_abc","object":"interaction","status":"requires_action","model":"alias","created":"2026-12-31T10:00:00Z","updated":"2026-12-31T10:00:00Z",
		"steps":[
			{"type":"thought","signature":"SIG","summary":[{"type":"text","text":"why"}]},
			{"type":"model_output","content":[{"type":"text","text":"Looking."}]},
			{"type":"function_call","id":"c1","name":"lookup","arguments":{"q":"a"}}],
		"usage":{"total_tokens":150,"total_input_tokens":100,"total_cached_tokens":40,"total_output_tokens":20,"total_thought_tokens":30,"total_tool_use_tokens":0,
			"input_tokens_by_modality":[{"modality":"text","tokens":100}],"cached_tokens_by_modality":[{"modality":"text","tokens":40}],"output_tokens_by_modality":[{"modality":"text","tokens":20}]}}`, string(out))
}

// TestDecodeResponseFailures keeps the documented error code and its status.
func TestDecodeResponseFailures(t *testing.T) {
	for body, want := range map[string]ir.StreamError{
		`{"status":"failed","error":{"code":"rate_limit_exceeded","message":"slow down"}}`: {Code: "rate_limit_exceeded", Message: "slow down", Status: http.StatusTooManyRequests},
		`{"error":{"code":"invalid_request","message":"bad"}}`:                             {Code: "invalid_request", Message: "bad", Status: http.StatusBadRequest},
		`{"status":"cancelled"}`: {Code: "api_error", Message: "interaction cancelled", Status: http.StatusBadGateway},
	} {
		_, err := DecodeResponse([]byte(body))
		var failure *ir.StreamError
		require.ErrorAs(t, err, &failure, body)
		require.Equal(t, want, *failure)
	}
	for _, body := range []string{`{}`, `{"status":"completed","usage":{"total_output_tokens":-1}}`} {
		_, err := DecodeResponse([]byte(body))
		require.Error(t, err, body)
	}
}

// TestErrorCodeStatus checks that the code sent to a client leads back to the
// same HTTP status.
func TestErrorCodeStatus(t *testing.T) {
	for _, status := range []int{400, 401, 402, 403, 404, 429, 503, 504} {
		require.Equal(t, status, streamError(&wireError{Code: ErrorCode(status)}).Status)
	}
	require.JSONEq(t, `{"error":{"code":"invalid_request","message":"no"}}`, string(EncodeError(ErrorCode(http.StatusUnprocessableEntity), "no")))
	require.JSONEq(t, `{"event_type":"error","error":{"code":"not_found","message":"no"}}`, string(EncodeErrorEvent("not_found", "no")))
	require.True(t, IsEndpoint(Endpoint) && IsEndpoint(Endpoint+"/v1_x/cancel"))
	require.False(t, IsEndpoint(Endpoint+"s") || IsEndpoint("/v1beta/models"))
}
