package provider

// ollama_cloud_rules.go declares Ollama Cloud's access modes and protocol
// roots. Both modes use the same key and addresses. A subscription is limited
// by five-hour and weekly windows, while a credit account spends a monthly
// amount. Usage comes from the managed browser reading of ollama.com, so no
// key-based usage query is declared here.

// Ollama Cloud's official roots.
const (
	DefaultOllamaCloudBaseURL          = "https://ollama.com/v1"
	DefaultOllamaCloudAnthropicBaseURL = "https://ollama.com"
)

// ollamaCloudRules declares Ollama Cloud's endpoints and provider policies.
func ollamaCloudRules() platformRules {
	mode := textModeRules{
		chatBase:      DefaultOllamaCloudBaseURL,
		messagesBase:  DefaultOllamaCloudAnthropicBaseURL,
		responsesBase: DefaultOllamaCloudBaseURL,
	}
	return platformRules{
		text: &textEndpointRules{
			defaultMode:          ProviderModeCoding,
			statelessResponses:   true,
			responsesClientTools: true,
			modes:                map[string]textModeRules{ProviderModeCoding: mode, ProviderModePayG: mode},
		},
		// The empty fixed adapter keeps relay query formats away from this platform.
		usage:                    usageMonitoringRules{fixedAdapter: true},
		countForbidden:           true,
		temporaryBalanceCooldown: true,
		explicitClaudePricing:    true,
		messagesAuthOverride:     true,
		apiKeyTLSFingerprint:     true,
		repairToolSchema:         true,
		apiKeyHeaderOverrides:    true,
	}
}
