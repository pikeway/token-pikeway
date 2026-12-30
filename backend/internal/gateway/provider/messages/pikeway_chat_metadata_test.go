package messages

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_chat_metadata_test.go covers authenticated context and exact provider/source boundaries.

func TestPikewayConvertedChatMetadata(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	request.Header.Set("X-Conversation-ID", "declared")
	attempt := &convertedAttempt{source: protocol.ProtocolOpenAIChatCompletions, provider: &gatewayprovider.ExecutionProvider{Record: providercore.Record{Platform: "anthropic", Type: "apikey"}}, c: &requestBoundaryFixture{Request: request}}
	body := []byte(`{"model":"claude-test","messages":[]}`)
	ctx := WithPikewayMetadataKey(t.Context(), 42)
	require.NotEmpty(t, gjson.GetBytes(attempt.pikewayChatMetadata(ctx, body), "metadata.user_id").String())
	require.Equal(t, body, attempt.pikewayChatMetadata(t.Context(), body))
	attempt.provider.Record.Type = "oauth"
	require.Equal(t, body, attempt.pikewayChatMetadata(ctx, body))
	attempt.provider.Record.Type = "apikey"
	attempt.source = protocol.ProtocolOpenAIResponses
	require.Equal(t, body, attempt.pikewayChatMetadata(ctx, body))
}
