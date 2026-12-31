package app

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/selection"
)

// request_filtered_test.go checks startup wiring of the filtered failover options.

func TestTextOptionsFilteredHostsWiring(t *testing.T) {
	empty := textOptions(nil)
	require.Empty(t, empty.OpenAIRequestFilteredHosts)

	cfg := &config.Config{}
	cfg.Gateway.Pikeway.OpenAIRequestFilteredHosts = []string{"a.example", "b.example"}
	options := textOptions(cfg)
	require.Equal(t, []string{"a.example", "b.example"}, options.OpenAIRequestFilteredHosts)

	cfg.Gateway.Pikeway.OpenAIRequestFilteredHosts[0] = "changed.example"
	require.Equal(t, "a.example", options.OpenAIRequestFilteredHosts[0], "text options keep an independent slice copy")

	bindings := provideTextAttemptBindings(transportBindings{}, &selection.Compatible{}, nil, nil, nil, nil, nil)
	require.NotNil(t, bindings.Selection.SelectText)
	require.NotNil(t, bindings.Selection.PrepareOpenAIRequestFilteredRetry)
}
