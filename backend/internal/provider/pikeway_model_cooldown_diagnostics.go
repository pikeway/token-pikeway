package provider

import (
	"encoding/json"
	"strings"
)

// pikeway_model_cooldown_diagnostics.go exposes bounded snapshot reasons for
// diagnostics. It never echoes arbitrary upstream text or changes admission.

// PikewayModelCooldownReason reads a scope's stored reason as a bounded category.
// @project-doc docs/architecture/provider_scheduling_and_cache.md#model_cooldown_diagnostics
func (r *Record) PikewayModelCooldownReason(scope string) string {
	if r == nil {
		return "other"
	}
	raw := strings.TrimSpace(r.modelRateLimitReason(scope))
	for _, known := range []string{
		ModelNotFoundReason, CodexPlanGatedModelReason,
		OpenAIImageRateLimitReason, OpenAIImageBalanceReason, OpenAIImageCapabilityLossReason,
		AnthropicFableWindowReason, AnthropicFableCreditsReason, BedrockThrottlingReason,
	} {
		if raw == known || strings.HasPrefix(raw, known+":") || strings.HasPrefix(raw, known+" ") {
			return known
		}
	}
	var payload struct {
		Source string `json:"source"`
		Scope  string `json:"scope"`
		Status int    `json:"status_code"`
	}
	if json.Unmarshal([]byte(raw), &payload) == nil {
		if payload.Source == ProviderSchedulingThresholdReasonSource {
			return ProviderSchedulingThresholdReasonSource
		}
		if payload.Scope == "model" && payload.Status >= 100 && payload.Status <= 599 {
			return "temp_unschedulable"
		}
	}
	return "other"
}
