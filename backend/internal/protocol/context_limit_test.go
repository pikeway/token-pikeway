package protocol

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestContextOverflowProjection covers the refusals of each vendor and the text
// that must not be mistaken for one.
func TestContextOverflowProjection(t *testing.T) {
	for _, message := range []string{
		"prompt is too long: 208310 tokens > 200000 maximum",
		"The input token count (1200000) exceeds the maximum number of tokens allowed (1048576).",
		"The input token count exceeds the maximum number of tokens allowed 1048576.",
		"Your input exceeds the context window of this model. Please adjust your input and try again.",
		"This model's maximum context length is 128000 tokens.",
	} {
		require.True(t, IsContextOverflowMessage(message), message)
		require.Equal(t, ContextOverflowCode, ContextOverflowErrorCode(400, "invalid_request_error", "", message))
		require.Equal(t, "specific", ContextOverflowErrorCode(400, "invalid_request_error", "specific", message))
		require.Empty(t, ContextOverflowErrorCode(429, "rate_limit_error", "", message))
		require.Regexp(t, "^prompt is too long: [^p]|^prompt is too long: 208310", ContextOverflowMessage(400, message))
		require.Equal(t, message, ContextOverflowMessage(502, message))
	}
	for _, message := range []string{
		"",
		"max_tokens: 200000 > 64000, which is the maximum allowed number of output tokens",
		"The output token count exceeds the maximum number of tokens allowed.",
		"input token count is invalid",
		"Invalid context",
	} {
		require.False(t, IsContextOverflowMessage(message), message)
		require.Equal(t, message, ContextOverflowMessage(400, message))
		require.Empty(t, ContextOverflowErrorCode(400, "invalid_request_error", "", message))
	}
}
