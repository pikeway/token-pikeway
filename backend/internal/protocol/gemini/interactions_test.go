package gemini

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestIsInteractionsEndpoint covers the entry, its resources, and a longer name.
func TestIsInteractionsEndpoint(t *testing.T) {
	for path, want := range map[string]bool{
		"/v1beta/interactions": true, "/v1beta/interactions/v1_a/cancel": true,
		"/v1beta/interactionsx": false, "/v1beta/models": false,
	} {
		require.Equal(t, want, IsInteractionsEndpoint(path), path)
	}
}

// TestInteractionsErrors checks both envelopes, and that a documented status
// survives the way through its code.
func TestInteractionsErrors(t *testing.T) {
	require.JSONEq(t, `{"error":{"code":"invalid_request","message":"no"}}`, string(EncodeInteractionsError(InteractionsErrorCode(422), "no")))
	require.JSONEq(t, `{"event_type":"error","error":{"code":"api_error","message":"no"}}`, string(EncodeInteractionsErrorEvent(InteractionsErrorCode(500), "no")))
	for _, status := range []int{400, 401, 402, 403, 404, 429, 502, 503, 504} {
		require.Equal(t, status, InteractionsErrorStatus(InteractionsErrorCode(status)))
	}
	require.Equal(t, "unimplemented", InteractionsErrorCode(501))
}
