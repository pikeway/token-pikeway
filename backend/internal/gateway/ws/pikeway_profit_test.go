package ws

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// expensiveProvider refuses the slot because of the group's margin rule.
type expensiveProvider struct{ EntryPorts }

func (expensiveProvider) AcquireProvider(ctx context.Context, id int64, _ int) (func(), bool, error) {
	requeststate.ProfitAllows(ctx, id, 2)
	return nil, false, requeststate.ProfitSelectionError(ctx, errors.New("too expensive"))
}

func TestPikewayProfitClosesTheConnection(t *testing.T) {
	ctx := requeststate.WithProfitGuard(t.Context(), requeststate.ProfitRules{
		Deduction: func(context.Context, int64) (float64, bool) { return 0, true },
		Peak:      func(context.Context, int64, time.Time) float64 { return 1 },
	}, &routing.Group{ID: 1}, func(context.Context, *routing.Group) float64 { return 1 })
	_, denied := (&entryLeases{ports: expensiveProvider{}}).provider(ctx, 7, 1)
	require.Equal(t, 1013, denied.Status, "the client may reconnect and gets another provider")
	require.Equal(t, requeststate.ProfitLimitMessage, denied.Reason)
	require.Equal(t, requeststate.ProfitLimitMessage, pikewayNoProviderReason(requeststate.ProfitSelectionError(ctx, errors.New("busy"))))
	require.Equal(t, "no available provider", pikewayNoProviderReason(errors.New("busy")))
}
