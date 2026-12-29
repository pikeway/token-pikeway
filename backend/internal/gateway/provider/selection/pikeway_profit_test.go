package selection

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	schedulercore "github.com/TokenFlux/TokenRouter/internal/scheduler"
)

type boundSession struct {
	schedulercore.StickyCache
	id int64
}

func profitContext(t *testing.T) context.Context {
	rules := requeststate.ProfitRules{
		Deduction: func(context.Context, int64) (float64, bool) { return 0.2, true },
		Peak:      func(context.Context, int64, time.Time) float64 { return 1 },
	}
	return requeststate.WithProfitGuard(requeststate.WithClientProtocol(t.Context(), protocol.ProtocolAnthropicMessages), rules,
		&routing.Group{ID: 1}, func(context.Context, *routing.Group) float64 { return 1 })
}

func costly(platform string, id int64, cost float64) *gatewayprovider.ExecutionProvider {
	return &gatewayprovider.ExecutionProvider{Record: providercore.Record{ID: id, Platform: platform, Type: "apikey", Status: "active", Schedulable: true, Concurrency: 5, RateMultiplier: &cost}}
}

func TestPikewayProfitHoldsForEveryPlatform(t *testing.T) {
	for _, platform := range []string{"anthropic", "antigravity", "gemini", "openai", "grok", "deepseek", "kimi", "qoder"} {
		ctx := profitContext(t)
		require.True(t, (&Generic{}).isProviderSchedulableForRPM(ctx, costly(platform, 1, 0.8), false), platform)
		require.False(t, (&Generic{}).isProviderSchedulableForRPM(ctx, costly(platform, 2, 0.81), true), platform)
		require.True(t, (&Generic{}).isProviderSchedulableForRPM(schedulercore.WithSelectOnly(ctx), costly(platform, 3, 9), false), "counting tokens is not charged")
	}
	ctx := profitContext(t)
	s := &Compatible{}
	require.Empty(t, s.candidateEligibilityReason(ctx, costly("openai", 1, 0.8), "", "", false, ""))
	require.Equal(t, "profit_margin", s.candidateEligibilityReason(ctx, costly("openai", 2, 0.81), "", "", false, ""))
	unset := costly("openai", 3, 0)
	unset.Record.RateMultiplier = nil // billed as 1
	require.Equal(t, "profit_margin", s.candidateEligibilityReason(ctx, unset, "", "", false, ""))
}

func (b *boundSession) GetSessionProviderID(context.Context, int64, string) (int64, error) {
	return b.id, nil
}

func (b *boundSession) SetSessionProviderID(_ context.Context, _ int64, _ string, id int64, _ time.Duration) error {
	b.id = id
	return nil
}

func (b *boundSession) DeleteSessionProviderID(context.Context, int64, string) error {
	b.id = 0
	return nil
}

func TestPikewayProfitKeepsStickyBinding(t *testing.T) {
	require.Nil(t, pikewayProfitSticky(nil))
	bound := &boundSession{id: 7}
	cache := pikewayProfitSticky(bound)
	ctx := profitContext(t)
	require.False(t, pikewayProfitAllows(ctx, costly("openai", 7, 5)))
	require.NoError(t, cache.DeleteSessionProviderID(ctx, 1, "s"))
	require.NoError(t, cache.SetSessionProviderID(ctx, 1, "s", 8, time.Hour))
	require.Equal(t, int64(7), bound.id, "the session returns to its provider later")

	// Any other reason to move the session still works.
	bound.id = 9
	require.NoError(t, cache.SetSessionProviderID(ctx, 1, "s", 8, time.Hour))
	require.Equal(t, int64(8), bound.id)
	require.NoError(t, cache.DeleteSessionProviderID(t.Context(), 1, "s"))
	require.Zero(t, bound.id)
}

func TestPikewayQuotaSkipsOnePlatform(t *testing.T) {
	ctx := requeststate.WithPlatformQuota(t.Context(), func(context.Context) map[string]string { return map[string]string{"openai": "daily"} })
	require.False(t, pikewayProfitAllows(ctx, costly("openai", 1, 1)))
	require.True(t, pikewayProfitAllows(ctx, costly("anthropic", 2, 1)))
	require.True(t, pikewayProfitAllows(schedulercore.WithSelectOnly(ctx), costly("openai", 3, 1)), "counting tokens is not charged")
}
