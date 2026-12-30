package pricing

import (
	"maps"
	"math"
	"strings"
)

// pikeway_reasoning.go selects final-effort token factors and merges administrator overrides.
// Explicit effort entries win over the legacy max field. Omitted entries retain
// inherited metadata, including catalog max defaults; none is distinct from an
// absent or unrecognized effort and continuous reasoning never selects a factor.

// @project-doc docs/domains/routing_and_billing.md#reasoning_effort_pricing
// ReasoningEffortBillingMultiplier returns the selected finite positive token factor.
func ReasoningEffortBillingMultiplier(effort string, pricing *ModelPricing) float64 {
	if pricing == nil {
		return 1
	}
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
	default:
		return 1
	}
	factor, found := pricing.ReasoningEffortMultipliers[effort]
	if !found && effort == "max" && pricing.MaxReasoningEffortMultiplier != nil {
		factor = *pricing.MaxReasoningEffortMultiplier
	}
	if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return 1
	}
	return factor
}

// ApplyConfigReasoningEffortMultipliers overlays supplied factors on private storage.
// A legacy max override also replaces an inherited generic max entry before the
// new map is applied, keeping old clients able to edit catalog-backed cards.
func ApplyConfigReasoningEffortMultipliers(price *ModelPricing, card *ModelPricingEntry) {
	if price == nil || card == nil {
		return
	}
	if card.MaxReasoningEffortMultiplier == nil && len(card.ReasoningEffortMultipliers) == 0 {
		return
	}
	price.ReasoningEffortMultipliers = maps.Clone(price.ReasoningEffortMultipliers)
	if card.MaxReasoningEffortMultiplier != nil {
		price.MaxReasoningEffortMultiplier = new(*card.MaxReasoningEffortMultiplier)
		delete(price.ReasoningEffortMultipliers, "max")
	}
	if len(card.ReasoningEffortMultipliers) > 0 {
		if price.ReasoningEffortMultipliers == nil {
			price.ReasoningEffortMultipliers = make(map[string]float64)
		}
		maps.Copy(price.ReasoningEffortMultipliers, card.ReasoningEffortMultipliers)
	}
}

// EffectiveReasoningEffortMultipliers returns independent display metadata.
// Legacy max defaults remain visible unless a generic max entry overrides them.
func EffectiveReasoningEffortMultipliers(price *ModelPricing) map[string]float64 {
	if price == nil {
		return nil
	}
	result := maps.Clone(price.ReasoningEffortMultipliers)
	if _, present := result["max"]; !present && price.MaxReasoningEffortMultiplier != nil {
		if result == nil {
			result = make(map[string]float64)
		}
		result["max"] = *price.MaxReasoningEffortMultiplier
	}
	return result
}

// applyReasoningDisplayModifiers shares effective effort factors with quote consumers.
func applyReasoningDisplayModifiers(display *ModelDisplayPricing, price *ModelPricing) {
	display.ReasoningEffortMultipliers = EffectiveReasoningEffortMultipliers(price)
	if factor := display.ReasoningEffortMultipliers["max"]; factor > 0 && factor != 1 {
		display.MaxReasoningEffortMultiplier = new(factor)
	}
}

// applyReasoningCardModifiers preserves interval and flat-price override precedence together.
func applyReasoningCardModifiers(price *ModelPricing, merged, card *ModelPricingEntry) {
	if card.MaxReasoningEffortMultiplier != nil {
		merged.MaxReasoningEffortMultiplier = card.MaxReasoningEffortMultiplier
		delete(merged.ReasoningEffortMultipliers, "max")
	}
	if len(card.ReasoningEffortMultipliers) > 0 {
		if merged.ReasoningEffortMultipliers == nil {
			merged.ReasoningEffortMultipliers = make(map[string]float64)
		}
		maps.Copy(merged.ReasoningEffortMultipliers, card.ReasoningEffortMultipliers)
	}
	ApplyConfigReasoningEffortMultipliers(price, card)
}
