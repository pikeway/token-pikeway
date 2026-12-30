package provider

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_transport_cooldown.go scopes the optional transport cooldown opt-out to OpenAI.

// PikewayTransportOptions affects only classified network failures, never HTTP auth or quota health.
type PikewayTransportOptions struct {
	DisableOpenAITransportErrorCooldown bool
}

func (s *TransportHealth) pikewaySkipCooldown(value *provider.Record) bool {
	return s.Pikeway.DisableOpenAITransportErrorCooldown && strings.EqualFold(value.Platform, "openai")
}
