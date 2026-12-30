package exchange

import (
	"context"

	"github.com/gin-gonic/gin"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/messages"
)

// pikeway_apikey_metadata.go carries the authenticated Key ID into the converted
// Messages runtime; callers cannot select it through request headers or body fields.

func pikewayMetadataContext(ctx context.Context, c *gin.Context) context.Context {
	return messages.WithPikewayMetadataKey(ctx, gatewayhttp.APIKeyIDFromContext(c))
}
