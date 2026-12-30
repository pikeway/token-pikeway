package app

import (
	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	provideradapter "github.com/TokenFlux/TokenRouter/internal/provider/provider"
)

// pikeway_gateway_compatibility.go binds startup compatibility choices at application boundaries.

func pikewayGatewayCompatibility(c *gin.Context, cfg *config.Config) {
	if c == nil || c.Request == nil || cfg == nil {
		return
	}
	value := cfg.Gateway.Pikeway
	c.Request = c.Request.WithContext(requeststate.WithPikewayCompatibility(c.Request.Context(), requeststate.PikewayCompatibility{
		MinResponsesOutputTokens:             int64(value.MinOutputTokens),
		AlphaSearchMaxConcurrentPerUser:      value.AlphaSearchMaxConcurrentPerUser,
		AlphaSearchWaitTimeoutSeconds:        value.AlphaSearchWaitTimeoutSeconds,
		AntigravityGeminiOmitIncludeThoughts: value.AntigravityGeminiOmitIncludeThoughts,
	}))
}

func pikewayTransportHealth(cfg *config.Config, health *provideradapter.TransportHealth) *provideradapter.TransportHealth {
	if cfg != nil {
		health.Pikeway.DisableOpenAITransportErrorCooldown = cfg.Gateway.Pikeway.DisableOpenAITransportErrorCooldown
	}
	return health
}
