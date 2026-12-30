package search

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/search/contract"
)

// pikeway_config_scenario_test.go covers config.go publication and manager.go
// snapshots for the additional suppliers, including credential retention and
// unresolved-proxy exclusion across configuration replacement.
func TestPikewaySupplierConfigPublication(t *testing.T) {
	for _, supplier := range []string{contract.ProviderTypeExa, contract.ProviderTypeSearchAPI} {
		t.Run(supplier, func(t *testing.T) {
			repo := &configFixture{}
			var published [][]contract.ProviderConfig
			registry := NewRegistry()
			service := NewConfigService(repo, nil, func(configs []contract.ProviderConfig, work *WorkGroup) *Manager {
				published = append(published, configs)
				return NewManager(configs, nil, noSearchExecutor{}, work)
			}, registry)
			cfg := &WebSearchEmulationConfig{Enabled: true, Providers: []WebSearchProviderConfig{{Type: supplier, APIKey: "fixture", QuotaLimit: searchQuotaFixture(10)}}}
			require.NoError(t, service.SaveWebSearchEmulationConfig(context.Background(), cfg))
			first := registry.Get()
			require.NotNil(t, first)
			cfg.Providers[0].APIKey = ""
			require.NoError(t, service.SaveWebSearchEmulationConfig(context.Background(), cfg))
			require.NotSame(t, first, registry.Get())
			require.True(t, first.retired.Load())
			require.Equal(t, "fixture", published[1][0].APIKey)
			// A captured retired manager remains usable while its shared work is admitted.
			_, selected, err := first.SearchWithBestProvider(context.Background(), contract.SearchRequest{Query: "fixture"})
			require.NoError(t, err)
			require.Equal(t, supplier, selected)
			cfg.Providers[0].ProxyID = searchQuotaFixture(22)
			require.NoError(t, service.SaveWebSearchEmulationConfig(context.Background(), cfg))
			require.Nil(t, registry.Get())
			require.Len(t, published, 2)
			require.NoError(t, service.StopContext(context.Background()))
		})
	}
	cfg := &WebSearchEmulationConfig{Providers: []WebSearchProviderConfig{{Type: contract.ProviderTypeExa}, {Type: contract.ProviderTypeSearchAPI}}}
	require.NoError(t, ValidateConfig(cfg))
	cfg.Providers = append(cfg.Providers, WebSearchProviderConfig{Type: contract.ProviderTypeExa})
	require.ErrorContains(t, ValidateConfig(cfg), "duplicate")
}
