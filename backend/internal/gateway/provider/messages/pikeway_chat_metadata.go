package messages

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
)

// pikeway_chat_metadata.go binds converted Chat session headers to API-key-scoped
// metadata only on direct Anthropic requests with an authenticated parsed Key.

type pikewayMetadataKey struct{}

func WithPikewayMetadataKey(ctx context.Context, keyID int64) context.Context {
	return context.WithValue(ctx, pikewayMetadataKey{}, keyID)
}

func (a *convertedAttempt) pikewayChatMetadata(ctx context.Context, body []byte) []byte {
	if a.source != protocol.ProtocolOpenAIChatCompletions || a.provider == nil || a.provider.Record.Platform != "anthropic" || a.provider.Record.Type != "apikey" || a.c == nil || !a.c.RequestPresent() {
		return body
	}
	keyID, _ := ctx.Value(pikewayMetadataKey{}).(int64)
	return anthropic.ApplyPikewayChatMetadata(a.c.RequestHeaders(), keyID, body)
}
