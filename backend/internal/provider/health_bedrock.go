package provider

import (
	"context"
	"net/http"
	"strings"
)

// health_bedrock.go tells apart the Bedrock failures that need different
// handling. AWS reports a blocked account and a missing model use-case form
// with ordinary request statuses, and its throttling quota belongs to one model
// in one region rather than to the credentials.

// BedrockThrottlingReason marks a model cooldown stored after a Bedrock 429.
const BedrockThrottlingReason = "bedrock_throttling"

// ApplyBedrockFailure handles the statuses with a Bedrock meaning. handled is
// false when the ordinary status rules should decide, and stop reports whether
// the provider was taken out of scheduling.
//
// Validation messages echo field names of the client's request, so account
// state only follows a complete message or a fixed beginning, never a substring.
func (s *HealthService) ApplyBedrockFailure(ctx context.Context, value *Record, status int, message, modelKey string) (handled, stop bool) {
	normalized := strings.ToLower(strings.TrimSpace(message))
	switch status {
	case http.StatusBadRequest:
		if strings.TrimSuffix(normalized, ".") == "operation not allowed" {
			s.ApplyAuthenticationFailure(ctx, value, "Bedrock account blocked (400): "+message)
			return true, true
		}
		// Every other 400 is about the request.
		return true, false
	case http.StatusNotFound:
		if strings.HasPrefix(normalized, "model use case details have not been submitted") {
			s.ApplyAuthenticationFailure(ctx, value, "Bedrock model use case not submitted (404): "+message)
			return true, true
		}
	case http.StatusTooManyRequests:
		if modelKey = strings.TrimSpace(modelKey); modelKey == "" {
			return false, false
		}
		cooldown, enabled := s.Fallback429Cooldown(ctx, value)
		if !enabled {
			s.options.Info("bedrock_throttling_cooldown_ignored", "provider_id", value.ID, "model", modelKey)
			return true, false
		}
		reset := s.options.Now().Add(cooldown)
		if err := s.providerRepo.SetModelRateLimit(ctx, value.ID, modelKey, reset, BedrockThrottlingReason); err != nil {
			s.options.Warn("bedrock_throttling_set_model_rate_limit_failed", "provider_id", value.ID, "model", modelKey, "error", err)
		}
		return true, false
	}
	return false, false
}
