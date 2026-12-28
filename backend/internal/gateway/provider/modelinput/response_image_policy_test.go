package modelinput

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestResponseImagePolicyOnlyBridgesOpenAI enables the bridge globally and by
// group. Other Responses platforms reject the hosted tool and stay without it.
func TestResponseImagePolicyOnlyBridgesOpenAI(t *testing.T) {
	policy := &ResponseImagePolicy{DefaultEnabled: true}
	key := &apikey.APIKey{Group: &routing.Group{ResponsesImagePolicy: capability.ResponsesImagePolicyEnabled}}
	for _, platform := range []string{capability.PlatformOpenAI, capability.PlatformKimi, capability.PlatformDeepseek, capability.PlatformMinimax, capability.PlatformGrok} {
		provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{Platform: platform, Type: capability.ProviderTypeAPIKey}}
		require.Equal(t, platform == capability.PlatformOpenAI, policy.Enabled(t.Context(), provider, nil), platform)
		require.Equal(t, platform == capability.PlatformOpenAI, policy.Enabled(t.Context(), provider, key), platform)
	}
	require.False(t, policy.Enabled(t.Context(), nil, key))
}
