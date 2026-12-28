package catalogue

import (
	"testing"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// TestGlobalCompactModelStaysOnServingProviders sends the global OpenAI model
// to other platforms only when their own mapping declares it.
func TestGlobalCompactModelStaysOnServingProviders(t *testing.T) {
	for _, test := range []struct {
		platform string         // selected provider platform
		mapping  map[string]any // provider model mapping
		want     string         // resolved compact model
	}{
		{"openai", nil, "gpt-5.4"},
		{"deepseek", nil, ""},
		{"deepseek", map[string]any{"alias": "deepseek-v4-pro"}, ""},
		{"deepseek", map[string]any{"gpt-5.4": "deepseek-v4-pro"}, "deepseek-v4-pro"},
	} {
		record := &provider.Record{ID: 1, Platform: test.platform, Type: "apikey", Credentials: map[string]any{}}
		if test.mapping != nil {
			record.Credentials["model_mapping"] = test.mapping
		}
		recovery := CompactModels{Default: "gpt-5.4"}.Recovery(&gatewayprovider.ExecutionProvider{Record: *record})
		require.Equal(t, test.want, recovery.ResolveModel("requested"), test.platform)
	}
}
