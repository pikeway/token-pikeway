package provider

import (
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// command_code_rules.go declares Command Code's endpoints, usage query, and the
// protocols of its model families. One account type exists, limited by plan
// windows and credits.

// Command Code's official roots.
const (
	DefaultCommandCodeBaseURL          = "https://api.commandcode.ai/provider/v1"
	DefaultCommandCodeAnthropicBaseURL = "https://api.commandcode.ai/provider"
)

// commandCodeModelProtocols lists the endpoints that serve each model family.
// The last entry covers every other model.
var commandCodeModelProtocols = []modelFamilyProtocols{
	{prefix: "claude-", protocols: []protocol.ProtocolID{protocol.ProtocolAnthropicMessages}},
	{prefix: "gpt-", protocols: []protocol.ProtocolID{protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions}},
	{prefix: "", protocols: []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions}},
}

// commandCodeRules declares Command Code's endpoints and provider policies.
func commandCodeRules() platformRules {
	return platformRules{
		text: &textEndpointRules{
			defaultMode:          ProviderModeCoding,
			statelessResponses:   true,
			responsesClientTools: true,
			modes: map[string]textModeRules{ProviderModeCoding: {
				chatBase:      DefaultCommandCodeBaseURL,
				messagesBase:  DefaultCommandCodeAnthropicBaseURL,
				responsesBase: DefaultCommandCodeBaseURL,
				usageAdapter:  usageview.UpstreamUsageAdapterCommandCode,
			}},
		},
		usage: usageMonitoringRules{
			enabled:       true,
			fixedAdapter:  true,
			officialHosts: []string{"api.commandcode.ai"},
		},
		countForbidden:           true,
		temporaryBalanceCooldown: true,
		messagesAuthOverride:     true,
		apiKeyTLSFingerprint:     true,
		repairToolSchema:         true,
		apiKeyHeaderOverrides:    true,
	}
}

// IsCommandCode reports whether this record uses the Command Code platform.
func (r *Record) IsCommandCode() bool {
	return r != nil && r.Platform == capability.PlatformCommandCode
}
