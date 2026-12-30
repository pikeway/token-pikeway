package messages

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	gatewayadapter "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/searchtools"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/search/contract"
)

// pikeway_search_scenario_test.go checks search.go passes credential evidence to
// the shared searchtools guard before intercepting a converted Messages request.

type pikewaySearchFixture struct {
	calls int
}

type pikewaySearchPolicy struct{}

func (p *pikewaySearchFixture) Current() searchtools.Searcher { return p }
func (p *pikewaySearchFixture) SearchWithBestProvider(context.Context, contract.SearchRequest) (*contract.SearchResponse, string, error) {
	p.calls++
	return &contract.SearchResponse{}, contract.ProviderTypeExa, nil
}
func (pikewaySearchPolicy) IsWebSearchEmulationEnabled(context.Context) bool     { return true }
func (pikewaySearchPolicy) Enabled(context.Context, int64, string) (bool, error) { return true, nil }

func TestPikewayMessagesSearchCredentials(t *testing.T) {
	for _, kind := range []string{capability.ProviderTypeOAuth, capability.ProviderTypeSetupToken, capability.ProviderTypeAPIKey} {
		t.Run(kind, func(t *testing.T) {
			fixture := &pikewaySearchFixture{}
			core := searchtools.NewEmulator(fixture, pikewaySearchPolicy{}, pikewaySearchPolicy{}, nil, nil, nil)
			runtime := &Runtime{dependencies: Dependencies{Search: core}}
			target := gatewayadapter.NewExecutionProvider(&provider.Record{Platform: capability.PlatformOpenAI, Type: kind, Extra: map[string]any{contract.FeatureKeyWebSearchEmulation: searchtools.ModeEnabled}})
			id := int64(42)
			body := []byte(`{"model":"fixture","tools":[{"type":"web_search"}],"messages":[{"role":"user","content":"fixture"}]}`)
			_, admitted := runtime.shouldEmulate(context.Background(), target, &id, body)
			require.Equal(t, kind == capability.ProviderTypeAPIKey, admitted)
			if kind != capability.ProviderTypeAPIKey {
				// No HTTP boundary is needed when OAuth keeps the ordinary native route.
				result, taken, err := runtime.EmulateSearch(context.Background(), nil, target, &id, body)
				require.NoError(t, err)
				require.False(t, taken)
				require.Nil(t, result)
			}
			require.Zero(t, fixture.calls)
		})
	}
}
