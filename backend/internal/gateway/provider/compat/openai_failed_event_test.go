package compat

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestFailedResponseHasRequiredMembers builds the terminal of a stream that
// ended with a bare error, as strict Responses clients must decode it.
func TestFailedResponseHasRequiredMembers(t *testing.T) {
	event := strings.TrimPrefix(BuildOpenAIResponseFailedSSE("r", "m", []byte(`{"type":"error","sequence_number":4,"error":{"message":"no"}}`), ""), "data: ")
	require.Equal(t, int64(4), gjson.Get(event, "sequence_number").Int())
	require.Positive(t, gjson.Get(event, "response.created_at").Int())
	require.True(t, gjson.Get(event, "response.output").IsArray())

	event = strings.TrimPrefix(BuildOpenAIResponseFailedSSE("r", "m", []byte(`{"response":{"created_at":7}}`), ""), "data: ")
	require.True(t, gjson.Get(event, "sequence_number").Exists())
	require.Equal(t, "upstream_error", gjson.Get(event, "response.error.code").String())
	require.Equal(t, int64(7), gjson.Get(event, "response.created_at").Int())
}

// TestFailedResponseReplacesCapacityCodes keeps a session alive that Codex would
// end on the upstream's own capacity codes.
func TestFailedResponseReplacesCapacityCodes(t *testing.T) {
	for code, want := range map[string]string{"server_is_overloaded": "server_error", "slow_down": "server_error", "quota": "quota"} {
		event := strings.TrimPrefix(BuildOpenAIResponseFailedSSE("r", "m", []byte(`{"error":{"code":"`+code+`","message":"no"}}`), ""), "data: ")
		require.Equal(t, want, gjson.Get(event, "response.error.code").String())
	}
}
