package routing

import (
	"fmt"
	"math"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	infraerrors "github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_reasoning.go validates fixed-effort price overrides before saving shared cards.
// Keys are canonical to avoid alias collisions; supplied neutral values preserve
// an explicit administrator choice while absent entries retain inherited defaults.

func checkReasoningEffortMultipliers(p pricing.ModelPricingEntry) error {
	for effort, factor := range p.ReasoningEffortMultipliers {
		switch effort {
		case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return infraerrors.BadRequest("INVALID_REASONING_EFFORT_MULTIPLIER", fmt.Sprintf("unsupported reasoning effort %q", effort))
		}
		if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
			return infraerrors.BadRequest("INVALID_REASONING_EFFORT_MULTIPLIER", fmt.Sprintf("reasoning_effort_multipliers.%s must be finite and > 0", effort))
		}
	}
	if len(p.ReasoningEffortMultipliers) > 0 && p.BillingMode != "" && p.BillingMode != pricing.BillingModeToken {
		return infraerrors.BadRequest("TIER_MULTIPLIER_UNSUPPORTED_BILLING_MODE", "reasoning effort multipliers only support token billing")
	}
	return nil
}
