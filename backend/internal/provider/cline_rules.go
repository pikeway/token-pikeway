package provider

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// cline_rules.go declares Cline's endpoint, usage query, and wallets. Cline
// offers Chat Completions only. One key draws on two independent wallets, chosen
// by the model name: cline-pass/* models use the ClinePass subscription and
// other paid models use prepaid credits. cline-free/* models use neither.

// Cline's official root and its wallet cooldown keys. Each key stops every model
// of one wallet.
const (
	DefaultClineBaseURL      = "https://api.cline.bot/api/v1"
	ClinePassRateLimitKey    = "cline:pass"
	ClineCreditsRateLimitKey = "cline:credits"
)

// clineRules declares Cline's endpoint and provider policies.
func clineRules() platformRules {
	return platformRules{
		text: &textEndpointRules{
			defaultMode: ProviderModePayG,
			modes: map[string]textModeRules{ProviderModePayG: {
				chatBase:     DefaultClineBaseURL,
				usageAdapter: usageview.UpstreamUsageAdapterCline,
			}},
		},
		usage: usageMonitoringRules{
			enabled:       true,
			fixedAdapter:  true,
			officialHosts: []string{"api.cline.bot"},
		},
		countForbidden:           true,
		temporaryBalanceCooldown: true,
		messagesAuthOverride:     true,
		apiKeyTLSFingerprint:     true,
		repairToolSchema:         true,
		apiKeyHeaderOverrides:    true,
	}
}

// ClineWalletRateLimitKey returns the cooldown key of the wallet that pays for
// a final Cline model. Free models and empty names have no wallet.
func ClineWalletRateLimitKey(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	switch {
	case model == "", strings.HasPrefix(model, "cline-free/"):
		return ""
	case strings.HasPrefix(model, "cline-pass/"):
		return ClinePassRateLimitKey
	default:
		return ClineCreditsRateLimitKey
	}
}

// IsCline reports whether this record uses the Cline platform.
func (r *Record) IsCline() bool { return r != nil && r.Platform == capability.PlatformCline }
