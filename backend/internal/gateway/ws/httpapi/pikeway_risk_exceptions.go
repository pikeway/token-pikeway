package httpapi

import (
	"context"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
)

// pikeway_risk_exceptions.go reads local policy using the current authenticated
// WS actor. Each turn checks current policy without changing upstream failures.

func (p *openAIWSEntryAdapter) PikewayRiskException(ctx context.Context) bool {
	return gatewayhttp.PikewayRiskException(ctx, p.bindings.Resources.Moderation, p.key)
}
