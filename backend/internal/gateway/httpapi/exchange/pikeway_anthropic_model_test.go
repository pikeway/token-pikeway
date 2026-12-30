package exchange

import (
	"testing"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_anthropic_model_test.go covers mapping misses and whitespace-only targets
// for adaptive providers without changing the original displayed client model.

func TestPikewayAnthropicFallbackBillingModel(t *testing.T) {
	for _, platform := range []string{"opencode", "kimi"} {
		for _, mapping := range []map[string]any{nil, {"model_mapping": map[string]any{"alias": "   "}}, {"model_mapping": map[string]any{"alias": " mapped "}}} {
			provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{Platform: platform, Type: "apikey", Credentials: mapping}}
			adapter := &openAINativeAnthropicAdapter{openAIMessagesExecutionAdapter: &openAIMessagesExecutionAdapter{provider: provider}}
			fallback := pikewayAnthropicFallbackModel("  alias  ")
			billing := adapter.BillingModel("  alias  ", fallback)
			want := "alias"
			if mapping != nil && mapping["model_mapping"].(map[string]any)["alias"] == " mapped " {
				want = "mapped"
			}
			require.Equal(t, want, billing)
			require.Equal(t, want, adapter.UpstreamModel(billing))
		}
	}
}
