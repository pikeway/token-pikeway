package routing

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
)

// pikeway_response_model_test.go checks strict disclosure configuration.

// TestResponseModelExposurePolicy preserves private defaults and rejects
// nonboolean management writes instead of interpreting truthy values.
func TestResponseModelExposurePolicy(t *testing.T) {
	var policy accessview.GroupRoutingPolicy
	require.False(t, policy.FeaturesConfig.ResponseModelExposed())
	for _, enabled := range []bool{true, false} {
		policy.FeaturesConfig = accessview.GroupFeaturesConfig{"expose_response_model": enabled}
		require.NoError(t, ValidateGroupRoutingPolicy(policy))
		require.Equal(t, enabled, policy.FeaturesConfig.ResponseModelExposed())
	}
	for _, invalid := range []any{"true", 1, nil, map[string]any{"openai": true}} {
		policy.FeaturesConfig["expose_response_model"] = invalid
		require.Error(t, ValidateGroupRoutingPolicy(policy))
		require.False(t, policy.FeaturesConfig.ResponseModelExposed())
	}
}
