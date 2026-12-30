package searchtools

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/search/contract"
)

// pikeway_emulation_test.go covers native credential exclusion before group inheritance.
func TestPikewayEmulationCredentialModes(t *testing.T) {
	for _, platform := range []string{capability.PlatformOpenAI, capability.PlatformAnthropic} {
		for _, kind := range []string{capability.ProviderTypeAPIKey, capability.ProviderTypeOAuth, capability.ProviderTypeSetupToken, ""} {
			for _, mode := range []string{ModeDefault, ModeEnabled, ModeDisabled} {
				for _, groupEnabled := range []bool{false, true} {
					for _, globalEnabled := range []bool{false, true} {
						t.Run(fmt.Sprintf("%s/%s/%s/group=%v/global=%v", platform, kind, mode, groupEnabled, globalEnabled), func(t *testing.T) {
							manager := &searchStub{}
							group := &pricingConfigStub{enabled: groupEnabled}
							settings := &settingStub{enabled: globalEnabled}
							core := NewEmulator(sourceStub{searcher: manager}, settings, group, nil, nil, nil)
							policy := &ProviderPolicy{Platform: platform, Type: kind, Extra: map[string]any{contract.FeatureKeyWebSearchEmulation: mode}}
							id := int64(42)
							snapshot, ok := core.ResolveSearcher(context.Background(), PolicyInput{
								Body: []byte(`{"tools":[{"type":"web_search"}]}`), Mode: ProviderMode(policy).Mode,
								Platform: platform, ProviderType: kind, GroupID: &id,
							})
							want := globalEnabled && groupEnabled
							if kind == capability.ProviderTypeAPIKey {
								if mode == ModeEnabled {
									want = globalEnabled
								}
								if mode == ModeDisabled {
									want = false
								}
							}
							if platform == capability.PlatformOpenAI && kind != capability.ProviderTypeAPIKey {
								want = false
								require.Zero(t, settings.calls)
								require.Zero(t, group.calls)
							}
							require.Equal(t, want, ok)
							if want {
								require.Same(t, manager, snapshot)
							} else {
								require.Nil(t, snapshot)
							}
							require.Zero(t, manager.calls)
						})
					}
				}
			}
		}
	}
}
