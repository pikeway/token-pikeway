package convert

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// TestLookupDeclaresStages requires a full conversion between every text pair,
// token counting only where both sides define it, and no pair without codecs.
// Interactions connect only to themselves.
func TestLookupDeclaresStages(t *testing.T) {
	counts := map[protocol.ProtocolID]bool{
		protocol.ProtocolAnthropicMessages: true, protocol.ProtocolOpenAIResponses: true, protocol.ProtocolGeminiGenerateContent: true,
	}
	for client := range clientCodecs {
		for upstream := range upstreamCodecs {
			converter, ok := Lookup(client, upstream)
			if imageProtocol(client) {
				require.Equal(t, upstream == protocol.ProtocolOpenAIResponses || upstream == protocol.ProtocolGeminiGenerateContent, ok, "%s to %s", client, upstream)
				require.False(t, converter.Supports(StageTokenCount))
				continue
			}
			if (client == protocol.ProtocolGeminiInteractions) != (upstream == protocol.ProtocolGeminiInteractions) {
				require.False(t, ok, "%s to %s", client, upstream)
				continue
			}
			require.True(t, ok, "%s to %s", client, upstream)
			require.Equal(t, client, converter.Client)
			require.Equal(t, upstream, converter.Upstream)
			require.True(t, converter.Supports(StagesClient|StagesUpstream))
			require.Equal(t, counts[client] && counts[upstream], converter.Supports(StageTokenCount), "%s to %s", client, upstream)
		}
	}
	for _, pair := range [][2]protocol.ProtocolID{
		{protocol.ProtocolQoderChat, protocol.ProtocolOpenAIResponses},
		{protocol.ProtocolOpenAIResponses, protocol.ProtocolImagesGenerations},
		{"unknown", protocol.ProtocolOpenAIResponses},
	} {
		_, ok := Lookup(pair[0], pair[1])
		require.False(t, ok, "%s to %s", pair[0], pair[1])
	}
}

// TestNewCountExchangeRejectsUncountablePair requires a clear error instead of
// a generation request for an upstream that cannot count.
func TestNewCountExchangeRejectsUncountablePair(t *testing.T) {
	_, err := NewCountExchange([]byte(`{"model":"m","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`), Options{
		Route: Route{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolOpenAIChatCompletions},
	})
	require.ErrorContains(t, err, "token counting")
}
