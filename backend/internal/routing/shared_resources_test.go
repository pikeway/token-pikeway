package routing

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
)

// shared_resources_test.go covers shared_resources.go and the reader of the same
// name in accessview.

// TestSharedUpstreamResourcesPolicy accepts bounded identifier lists only and
// shares nothing by default.
func TestSharedUpstreamResourcesPolicy(t *testing.T) {
	var policy accessview.GroupRoutingPolicy
	require.Empty(t, policy.FeaturesConfig.SharedUpstreamResources())
	require.NoError(t, ValidateGroupRoutingPolicy(policy))
	for _, valid := range []any{[]any{}, []any{"vs_1", "*"}, []string{"vs_1", "files/a"}} {
		policy.FeaturesConfig = accessview.GroupFeaturesConfig{"shared_upstream_resources": valid}
		require.NoError(t, ValidateGroupRoutingPolicy(policy), "%v", valid)
	}
	require.Equal(t, []string{"vs_1", "files/a"}, policy.FeaturesConfig.SharedUpstreamResources())
	for _, invalid := range []any{
		nil, "vs_1", true,
		map[string]any{},
		[]any{"vs_1", 1},
		[]any{""},
		[]any{" vs_1"},
		[]any{"vs_*"},
		[]any{strings.Repeat("a", 513)},
		slices.Repeat([]string{"vs_1"}, 1001),
	} {
		policy.FeaturesConfig["shared_upstream_resources"] = invalid
		require.Error(t, ValidateGroupRoutingPolicy(policy), "%.40v", invalid)
	}
}
