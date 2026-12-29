package ws

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/pkg/requestcontext"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// expensiveProvider refuses the slot because of the group's margin rule.
type expensiveProvider struct{ EntryPorts }

// quotaAdmission uses the same restart as the HTTP adapter after reauthorization.
type quotaAdmission struct{ recordedAdmission }

func (expensiveProvider) AcquireProvider(ctx context.Context, id int64, _ int) (func(), bool, error) {
	requeststate.ProfitAllows(ctx, id, 2)
	return nil, false, requeststate.ProfitSelectionError(ctx, errors.New("too expensive"))
}

func (r *quotaAdmission) AuthorizeTurn(ctx context.Context) error {
	requeststate.RestartPlatformQuota(ctx)
	return r.recordedAdmission.AuthorizeTurn(ctx)
}

func TestPikewayQuotaRejectsLaterTurn(t *testing.T) {
	blocked := false
	ctx := requeststate.WithPlatformQuota(t.Context(), func(context.Context) map[string]string {
		if blocked {
			return map[string]string{"openai": "daily"}
		}
		return nil
	})
	ctx, abort := requestcontext.WithAbort(ctx)
	defer abort()
	ports := &quotaAdmission{}
	records := newEntryRequestRecords(ctx)
	defer records.close()
	session := &entrySession{ports: ports, leases: entryLeases{ports: ports, abort: abort}}
	attempt := entryAttempt{session: session, ctx: ctx, records: records.attempt(), selection: &EntrySelection{
		Provider: &EntryProvider{ProviderSnapshot: provider.ProviderSnapshot{ID: 7, Platform: "openai"}},
	}}
	require.True(t, requeststate.PlatformQuotaAllows(ctx, "openai"), "first selection is allowed")
	require.NoError(t, attempt.beforeTurn(1))
	blocked = true
	err := attempt.beforeTurn(2)
	var denied *ClientCloseError
	require.ErrorAs(t, err, &denied)
	require.Equal(t, 1013, denied.Status)
	require.Equal(t, "Your daily spending limit for openai is used up", denied.Reason)
	require.Equal(t, []string{"user", "authorize", "release-user"}, ports.events, "no provider slot or upstream request is acquired")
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
