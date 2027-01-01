package provider

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// Command Code serves each model family on fixed endpoints, so the table must
// select the family from names with vendor qualifiers and mixed case.
func TestCommandCodeModelProtocols(t *testing.T) {
	table := (&Record{Platform: capability.PlatformCommandCode, Type: capability.ProviderTypeAPIKey}).ModelProtocols()
	for model, want := range map[string][]protocol.ProtocolID{
		"claude-sonnet-5-5":           {protocol.ProtocolAnthropicMessages},
		"anthropic/Claude-Sonnet-5-5": {protocol.ProtocolAnthropicMessages},
		"gpt-5.6":                     {protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions},
		"deepseek/deepseek-v4-flash":  {protocol.ProtocolOpenAIChatCompletions},
		"":                            nil,
	} {
		require.Equal(t, want, table.For(model), model)
	}
}

// Platforms without a table accept every enabled protocol for each model.
func TestModelProtocolsAbsentForUniformPlatforms(t *testing.T) {
	for _, platform := range []string{capability.PlatformOllamaCloud, capability.PlatformCline, capability.PlatformKimi} {
		table := (&Record{Platform: platform, Type: capability.ProviderTypeAPIKey}).ModelProtocols()
		require.Nil(t, table, platform)
		require.Empty(t, table.For("any-model"))
	}
}
