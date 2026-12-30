package routing

import (
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
)

// pikeway_response_model.go rejects nonboolean disclosure settings on writes.

// pikewayValidateResponseModelPolicy preserves the distinction between an
// omitted private default and an explicit boolean disclosure decision.
func pikewayValidateResponseModelPolicy(policy accessview.GroupRoutingPolicy) error {
	if value, found := policy.FeaturesConfig["expose_response_model"]; found {
		if _, ok := value.(bool); !ok {
			return apperror.BadRequest("INVALID_ROUTING_POLICY", "expose_response_model must be a boolean")
		}
	}
	return nil
}
