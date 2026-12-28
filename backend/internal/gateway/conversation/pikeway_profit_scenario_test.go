package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

type profitLoopFixture struct {
	responseFixture
	ctx context.Context
}

func (p *profitLoopFixture) Context() context.Context { return p.ctx }

// A provider whose cost rose while the request waited is replaced by another one.
func TestRunReplacesProviderThatBecameTooExpensive(t *testing.T) {
	rules := requeststate.ProfitRules{
		Deduction: func(context.Context, int64) (float64, bool) { return 0, true },
		Peak:      func(context.Context, int64, time.Time) float64 { return 1 },
		Cost:      func(_ context.Context, id int64) (float64, bool) { return map[int64]float64{1: 2, 2: 1}[id], true },
	}
	ctx := requeststate.WithClientProtocol(t.Context(), protocol.ProtocolOpenAIResponses)
	ctx = requeststate.WithProfitGuard(ctx, rules, &routing.Group{ID: 1}, func(context.Context, *routing.Group) float64 { return 1 })
	require.True(t, requeststate.ProfitAllows(ctx, 1, 1), "cheap enough when it was selected")
	p := &profitLoopFixture{ctx: ctx}
	p.outcomes = []Outcome{{Completion: Completed}}
	_, err := Run(Options{MaxSwitches: 1}, p)
	require.NoError(t, err)
	require.Equal(t, []int64{1, 2}, p.providers)
	require.Equal(t, 1, p.forwarded)
	require.Zero(t, p.switched, "it does not use up a retry")
}
