package exchange

import (
	"context"

	"github.com/gin-gonic/gin"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_openai_capacity.go shares overload rule handling between ordinary
// HTTP health and SSE terminals before generic provider suspension can run.

func (p *OpenAIResponseOutput) pikewayCapacityEffects(c *gin.Context, value *gatewayprovider.ExecutionProvider, failure openai.StreamFailure, models []string) (bool, bool) {
	if value == nil || value.Record.Platform != capability.PlatformOpenAI || !openai.IsOpenAIRequestScopedCapacityShed("", failure.Payload) {
		return false, false
	}
	if p.Health == nil {
		return false, true
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	status := failure.EventStatus
	if status == 0 {
		status = failure.Status
	}
	return p.Health.ApplyTempRules(ctx, value.View(), status, failure.Payload, requeststate.HealthModel(ctx, models)), true
}
