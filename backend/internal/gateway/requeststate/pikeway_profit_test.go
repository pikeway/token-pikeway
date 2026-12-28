package requeststate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// profitFixture has a peak factor of 2 and costs that a test can change.
type profitFixture struct {
	off   bool
	peak  float64
	costs map[int64]float64
}

func (f *profitFixture) context(t *testing.T, source protocol.ProtocolID, group *routing.Group) context.Context {
	rules := ProfitRules{
		Deduction: func(context.Context, int64) (float64, bool) { return 0.25, !f.off },
		Peak:      func(context.Context, int64, time.Time) float64 { return f.peak },
		Cost:      func(_ context.Context, id int64) (float64, bool) { cost, ok := f.costs[id]; return cost, ok },
	}
	return WithProfitGuard(WithClientProtocol(t.Context(), source), rules, group, groupPrice)
}

func groupPrice(_ context.Context, group *routing.Group) float64 { return group.RateMultiplier }

func TestProfitLimitIsFixedAtRequestStart(t *testing.T) {
	f := &profitFixture{peak: 2}
	ctx := f.context(t, protocol.ProtocolAnthropicMessages, &routing.Group{ID: 1, RateMultiplier: 1})
	require.True(t, ProfitAllows(ctx, 10, 1.5), "1 x 2 x (1 - 0.25)")
	require.False(t, ProfitAllows(ctx, 11, 1.51))
	f.peak = 1 // the peak window ends while the request runs
	require.True(t, ProfitAllows(ctx, 12, 1.5))
	require.False(t, ProfitAllows(ctx, 11, 0.1), "a refused provider stays refused, so retries end")

	require.True(t, ProfitAllows(t.Context(), 11, 99), "no guard, no rule")
	f.off = true
	require.True(t, ProfitAllows(f.context(t, protocol.ProtocolAnthropicMessages, &routing.Group{ID: 1}), 11, 99), "switched off")
}

func TestProfitLimitIgnoresPeakSurchargeForMedia(t *testing.T) {
	f := &profitFixture{peak: 2}
	ctx := f.context(t, protocol.ProtocolImagesGenerations, &routing.Group{ID: 1, RateMultiplier: 1})
	require.True(t, ProfitAllows(ctx, 10, 0.75))
	require.False(t, ProfitAllows(ctx, 11, 0.76))
	f.peak = 0.5
	ctx = f.context(t, protocol.ProtocolImagesGenerations, &routing.Group{ID: 1, RateMultiplier: 1})
	require.False(t, ProfitAllows(ctx, 10, 0.75))
}

func TestProfitCheckAfterWait(t *testing.T) {
	f := &profitFixture{peak: 1, costs: map[int64]float64{10: 5}}
	ctx := f.context(t, protocol.ProtocolAnthropicMessages, &routing.Group{ID: 1, RateMultiplier: 1})
	require.True(t, ProfitStillAllows(ctx, 10), "nothing was selected: reading an earlier video is free")
	require.True(t, ProfitAllows(ctx, 10, 0.5))
	require.False(t, ProfitStillAllows(ctx, 10), "the cost rose while waiting")
	require.True(t, ProfitStillAllows(ctx, 11), "unreadable cost")
	require.False(t, ProfitAllows(ctx, 10, 0.5))

	busy := errors.New("no available providers")
	err := ProfitSelectionError(ctx, busy)
	require.ErrorIs(t, err, busy)
	require.True(t, IsProfitLimit(err))
	require.Equal(t, ProfitLimitMessage, err.Error())
	require.True(t, ProfitExhausted(ctx))
}

func TestProfitSelectionErrorNeedsARefusal(t *testing.T) {
	f := &profitFixture{peak: 1}
	ctx := f.context(t, protocol.ProtocolAnthropicMessages, &routing.Group{ID: 1, RateMultiplier: 1})
	require.True(t, ProfitAllows(ctx, 10, 0.5))
	busy := errors.New("busy")
	require.Equal(t, busy, ProfitSelectionError(ctx, busy))
	require.False(t, ProfitExhausted(ctx))
}

func TestProfitLimitPerGroupAndTurn(t *testing.T) {
	f := &profitFixture{peak: 1}
	ctx := f.context(t, protocol.ProtocolResponsesWebSocket, &routing.Group{ID: 1, RateMultiplier: 1})
	require.False(t, ProfitAllows(ctx, 10, 1))
	other := WithGroup(ctx, &routing.Group{ID: 2, RateMultiplier: 4})
	require.True(t, ProfitAllows(other, 10, 1), "the group that serves the request sets the price")

	// The next turn uses the price of now, also when the connection holds an older group.
	RestartProfitGuard(WithGroup(ctx, &routing.Group{ID: 1, RateMultiplier: 1}), &routing.Group{ID: 1, RateMultiplier: 4}, groupPrice)
	require.True(t, ProfitAllows(ctx, 10, 3))
	require.False(t, ProfitAllows(ctx, 11, 3.1))
}
