package openai

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	protocolopenai "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// TestIsOpenAICodexPlanGatedModelError compares detail and nested-message plan
// rejection with unrelated, empty, and different-status bodies. It checks
// supported Codex plan evidence qualifies only under the expected 400 status.
func TestIsOpenAICodexPlanGatedModelError(t *testing.T) {
	tests := []struct {
		name       string // plan rejection case description
		statusCode int    // upstream fixture HTTP status
		body       []byte // upstream plan rejection bytes
		want       bool   // expected plan rejection result
	}{
		{
			name:       "400 codex plan gated detail payload",
			statusCode: http.StatusBadRequest,
			body:       []byte(`{"detail":"The 'gpt-5.6-sol' model is not supported when using Codex with a ChatGPT provider."}`),
			want:       true,
		},
		{
			name:       "400 codex plan gated error message payload",
			statusCode: http.StatusBadRequest,
			body:       []byte(`{"error":{"message":"The 'gpt-5.4' model is not supported when using Codex with a ChatGPT provider."}}`),
			want:       true,
		},
		{
			name:       "400 unrelated invalid request does not match",
			statusCode: http.StatusBadRequest,
			body:       []byte(`{"error":{"message":"Invalid schema for response_format 'agentic_plan'"}}`),
			want:       false,
		},
		{
			name:       "404 with plan gated message does not match",
			statusCode: http.StatusNotFound,
			body:       []byte(`{"detail":"The 'gpt-5.6-sol' model is not supported when using Codex with a ChatGPT provider."}`),
			want:       false,
		},
		{
			name:       "400 empty body does not match",
			statusCode: http.StatusBadRequest,
			body:       nil,
			want:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsCodexPlanGatedModelError(tt.statusCode, tt.body); got != tt.want {
				t.Fatalf("IsCodexPlanGatedModelError() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestExtractOpenAISSETerminalEventUsesEventField supplies an error frame whose
// JSON omits its event type. It checks the event line supplies terminal
// classification and the nested failure message remains readable.
func TestExtractOpenAISSETerminalEventUsesEventField(t *testing.T) {
	t.Parallel()

	body := "event: error\n" +
		"data: {\"error\":{\"message\":\"provider failed\"}}\n\n" +
		"data: [DONE]\n\n"
	eventType, payload, ok := protocolopenai.ExtractOpenAISSETerminalEvent(body)
	require.True(t, ok)
	require.Equal(t, "error", eventType)
	require.Equal(t, "provider failed", ExtractOpenAISSEErrorMessage(payload))
}

// TestEventFailureStatus separates explicit terminal status from remediation.
func TestEventFailureStatus(t *testing.T) {
	for _, tc := range []struct {
		payload string
		want    int
	}{
		{`{"type":"error","status_code":413,"error":{"type":"invalid_request_error"}}`, 413},
		{`{"type":"response.failed","response":{"error":{"status_code":413,"code":"context_length_exceeded"}}}`, 413},
		{`{"error":{"status_code":415,"type":"rate_limit_error"}}`, 415},
		{`{"error":{"type":"invalid_request_error","code":"context_length_exceeded"}}`, 400},
		{`{"error":{"code":"request_too_large"}}`, 413},
		{`{"status":422,"error":{"message":"please retry"}}`, 422},
	} {
		payload := []byte(tc.payload)
		msg := ExtractOpenAISSEErrorMessage(payload)
		require.Equal(t, tc.want, ClassifyStreamFailure(payload, msg).Status)
		require.False(t, OpenAIStreamFailedEventShouldFailover(payload, msg))
		require.False(t, OpenAIStreamErrorEventShouldFailover(payload, msg))
	}
}

// TestSanitizeOpenAIResponseFailedEventStripsSafetyReview keeps the public
// error fields but never another user's review text, before and after output
// and when only the SSE event name identifies the failure.
func TestSanitizeOpenAIResponseFailedEventStripsSafetyReview(t *testing.T) {
	for _, tt := range []struct{ event, body string }{
		{"response.failed", `{"type":"response.failed","response":{"id":"r","error":{"code":"c","message":"m","misalignment":{"text":"private"}}}}`},
		{"response.failed", `{"response":{"error":{"code":"c","message":"m","misalignment":"private"}}}`},
		{"error", `{"type":"error","error":{"code":"c","message":"m","misalignment":{"text":"private"}}}`},
	} {
		for _, started := range []bool{false, true} {
			got, changed := SanitizeOpenAIResponseFailedEventForClient([]byte(tt.body), tt.event, started)
			require.True(t, changed)
			require.NotContains(t, string(got), "private")
			require.Contains(t, string(got), `"message":"m"`)
		}
	}
}

func TestStreamCredentialFailureReadsStatusAlias(t *testing.T) {
	for payload, want := range map[string]bool{
		`{"error":{"status":401}}`:                                       true,
		`{"type":"response.failed","response":{"error":{"status":401}}}`: true,
		`{"error":{"status":429}}`:                                       false,
		`{"type":"response.failed","response":{"status":"failed"}}`:      false,
	} {
		require.Equal(t, want, OpenAIStreamCredentialAuthFailure([]byte(payload)), payload)
	}
}

func TestCapacityShedDropsRetryDelay(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`{"error":{"code":"slow_down","retry_after":326,"headers":{"Retry-After":"326","x-id":"a"}}}`, `{"error":{"code":"server_error","headers":{"x-id":"a"}}}`},
		{`{"response":{"error":{"code":"server_error","message":"Server is overloaded","resets_in_seconds":9,"headers":{"retry-after-ms":"9000"}}}}`, `{"response":{"error":{"code":"server_error","message":"Server is overloaded","headers":{}}}}`},
		{`{"error":{"code":"rate_limit_exceeded","resets_in_seconds":9}}`, `{"error":{"code":"rate_limit_exceeded","resets_in_seconds":9}}`},
	} {
		got, changed := SanitizeOpenAICapacityShedErrorCodeForClient([]byte(tc.in))
		require.JSONEq(t, tc.want, string(got))
		require.Equal(t, tc.in != tc.want, changed)
	}
}

func TestEmptyStreamContentIsNotOutput(t *testing.T) {
	for _, tc := range []struct {
		event, data string
		want        bool
	}{
		{"response.output_text.delta", `{"delta":""}`, false},
		{"response.output_text.delta", `{"delta":" "}`, true},
		{"response.output_text.delta", `{"delta":{}}`, true},
		{"response.output_text.delta", `{"delta":"`, true},
		{"response.function_call_arguments.delta", `{"delta":""}`, false},
		{"response.output_text.done", `{"text":""}`, false},
		{"response.refusal.done", `{"refusal":"no"}`, true},
		{"response.content_part.done", `{"part":{"type":"output_text","text":""}}`, false},
		{"response.content_part.done", `{"part":{"type":"refusal","refusal":"no"}}`, true},
		{"response.reasoning_summary_part.done", `{"part":{"type":"summary_text","text":""}}`, false},
	} {
		require.Equal(t, tc.want, OpenAIStreamDataStartsClientOutput(tc.data, tc.event), tc.event+tc.data)
	}
}
