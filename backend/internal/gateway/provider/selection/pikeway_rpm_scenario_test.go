package selection

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	schedulercore "github.com/TokenFlux/TokenRouter/internal/scheduler"
)

type fixedRPM struct {
	schedulercore.RPMCache
	count int
}

func (f fixedRPM) GetRPM(context.Context, int64) (int, error) { return f.count, nil }

func TestPikewayRPMLimitForEveryProvider(t *testing.T) {
	allowed := func(platform string, base, count int, sticky bool) bool {
		p := &gatewayprovider.ExecutionProvider{Record: providercore.Record{ID: 1, Platform: platform, Type: "oauth", Concurrency: 5, Extra: map[string]any{"base_rpm": base}}}
		return (&Generic{rpmCache: fixedRPM{count: count}}).isProviderSchedulableForRPM(t.Context(), p, sticky)
	}
	require.True(t, allowed("antigravity", 10, 9, false))
	require.False(t, allowed("antigravity", 10, 10, false))
	require.False(t, allowed("antigravity", 10, 10, true), "no reserve for sticky sessions")
	require.True(t, allowed("antigravity", 0, 99, false), "no limit")
	require.True(t, allowed("anthropic", 10, 10, true), "Claude keeps its reserve")
	require.False(t, allowed("anthropic", 10, 10, false))
}
