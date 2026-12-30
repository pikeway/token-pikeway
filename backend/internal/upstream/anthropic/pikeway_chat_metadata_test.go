package anthropic

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_chat_metadata_test.go verifies stable per-Key affinity and existing identity preservation.

func TestPikewayAPIKeyChatMetadata(t *testing.T) {
	body := []byte(`{"model":"claude-test","messages":[{"role":"user","content":"hello"}]}`)
	headers := http.Header{"X-Conversation-Id": []string{"private-session"}}
	first := ApplyPikewayChatMetadata(headers, 1, body)
	value := gjson.GetBytes(first, "metadata.user_id").String()
	require.NotEmpty(t, value)
	require.NotContains(t, value, "private-session")
	require.Equal(t, first, ApplyPikewayChatMetadata(headers, 1, body))
	require.NotEqual(t, first, ApplyPikewayChatMetadata(headers, 2, body))
	require.Equal(t, first, ApplyPikewayChatMetadata(headers, 1, first))
	require.Equal(t, body, ApplyPikewayChatMetadata(headers, 0, body))
	require.Equal(t, body, ApplyPikewayChatMetadata(nil, 1, body))
	headers.Set("X-Claude-Code-Session-Id", "declared")
	require.Equal(t, body, ApplyPikewayChatMetadata(headers, 1, body))
}
