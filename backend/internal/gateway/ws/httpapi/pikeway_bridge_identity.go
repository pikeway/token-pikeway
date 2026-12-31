package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	provideradapter "github.com/TokenFlux/TokenRouter/internal/provider/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_bridge_identity.go prepares one HTTP-bridged turn's existing session policy.
// Headers and client_metadata share one freshly resolved state. Clear staging
// before any body edit so a failed preparation or a switch to an API-key provider
// cannot leave a previous turn's IDs available to request builders.

func pikewayPrepareBridgeIdentity(c *gin.Context, provider *gatewayprovider.ExecutionProvider, body []byte) ([]byte, error) {
	gatewayhttp.StageCodexFingerprintIDs(c, nil)
	gatewayhttp.PrepareCodexIdentity(c, provider)
	if provider == nil || !provider.View().UsesOpenAICodexProtocol() {
		return body, nil
	}
	namespace := provideradapter.CodexIdentityNamespace(provider.View())
	updated, _, err := openai.ApplyCodexProviderIdentityClientMetadataRaw(body, namespace, gatewayhttp.APIKeyIDFromContext(c), gatewayhttp.CodexClientSessionID(c))
	if err != nil {
		return nil, err
	}
	var headers http.Header
	if c != nil && c.Request != nil {
		headers = c.Request.Header
	}
	ids := provideradapter.CodexFingerprintIDsFromRequest(provider.View(), headers)
	updated, _, err = openai.ApplyCodexFingerprintClientMetadataRaw(updated, ids)
	if err != nil {
		return nil, err
	}
	gatewayhttp.StageCodexFingerprintIDs(c, ids)
	return updated, nil
}
