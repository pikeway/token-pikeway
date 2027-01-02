package capture

import (
	"net/http"

	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_served_model.go records the model that ChatGPT's response headers name.

// pikewayUpstreamResponseModel returns the model to record as the upstream's own
// word. ChatGPT's header wins over the reply's model field when it names another
// model. Other upstreams use that header for dated or internal names, and a
// WebSocket handshake can belong to an earlier turn, so both keep the field.
func pikewayUpstreamResponseModel(v *gatewayexecution.Observation, a *provider.Record) string {
	if a == nil || !a.IsOpenAIOAuthLike() || v.OpenAIWSMode {
		return v.UpstreamResponseModel
	}
	declared := v.UpstreamResponseModel
	if declared == "" {
		declared = v.UpstreamModel
	}
	if served := protocol.PikewayServedModel(http.Header(v.UpstreamHeaders).Get); protocol.PikewayOtherModel(declared, served) {
		return served
	}
	return v.UpstreamResponseModel
}
