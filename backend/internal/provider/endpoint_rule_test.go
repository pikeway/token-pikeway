package provider

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// endpoint_rule_test.go checks which records may receive opt-in operations.

// TestArkVideoTasksNeedExplicitSelection checks that a new or legacy provider
// never receives Ark tasks until an administrator selects them for its address.
func TestArkVideoTasksNeedExplicitSelection(t *testing.T) {
	record := func(kind string, credentials map[string]any) *Record {
		return &Record{Platform: capability.PlatformOpenAI, Type: kind, Credentials: credentials}
	}
	selected := []any{string(protocol.ProtocolArkVideoTasks)}
	for name, tc := range map[string]struct {
		record *Record
		want   bool
	}{
		"selected":       {record(capability.ProviderTypeAPIKey, map[string]any{"base_url": "https://ark.example.com", UpstreamProtocolsKey: selected}), true},
		"no address":     {record(capability.ProviderTypeAPIKey, map[string]any{UpstreamProtocolsKey: selected}), false},
		"other protocol": {record(capability.ProviderTypeAPIKey, map[string]any{"base_url": "https://ark.example.com", UpstreamProtocolsKey: []any{string(protocol.ProtocolOpenAIResponses)}}), false},
		"legacy record":  {record(capability.ProviderTypeAPIKey, map[string]any{"base_url": "https://ark.example.com"}), false},
		"oauth":          {record(capability.ProviderTypeOAuth, map[string]any{"base_url": "https://ark.example.com", UpstreamProtocolsKey: selected}), false},
	} {
		require.Equal(t, tc.want, tc.record.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityArkVideoTasks, nil), name)
	}
}
