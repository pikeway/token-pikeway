package pikeway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// claude_plan_test.go covers plan names and the daily schedule.

func TestClaudePlanName(t *testing.T) {
	for _, c := range [][3]string{
		{"claude_max", "default_claude_max_20x", "Ultra"},
		{"claude_max", "default_claude_max_5x", "Max"},
		{"claude_pro", "default_claude_ai", "Pro"},
		{"claude_team", "", "Team"},
		{"claude_enterprise", "", "Enterprise"},
		{"claude_new", "", "new"},
	} {
		require.Equal(t, c[2], claudePlanName(c[0], c[1]), c)
	}
}

type claudePlanRepoStub struct{ accounts []provider.Record }

func (r *claudePlanRepoStub) ListByPlatform(ctx context.Context, platform string) ([]provider.Record, error) {
	return r.accounts, nil
}
func (r *claudePlanRepoStub) UpdateExtra(ctx context.Context, id int64, updates map[string]any) error {
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			if r.accounts[i].Extra == nil {
				r.accounts[i].Extra = map[string]any{}
			}
			for k, v := range updates {
				r.accounts[i].Extra[k] = v
			}
		}
	}
	return nil
}

func TestClaudePlanSync_Schedule(t *testing.T) {
	creds := map[string]any{"scope": "user:inference user:profile"}
	ok := func(id int64) provider.Record {
		return provider.Record{ID: id, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, Credentials: creds}
	}
	noScope, token, disabled := ok(3), ok(4), ok(5)
	noScope.Credentials = map[string]any{"scope": "user:inference"}
	token.Type = capability.ProviderTypeSetupToken
	disabled.Status = provider.StatusDisabled
	repo := &claudePlanRepoStub{accounts: []provider.Record{ok(1), ok(2), noScope, token, disabled}}
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	var calls []int64
	s := &ClaudePlanSync{accounts: repo, now: func() time.Time { return now }, failed: map[int64]time.Time{},
		fetch: func(ctx context.Context, p *provider.Record) (string, string, error) {
			calls = append(calls, p.ID)
			if p.ID == 2 {
				return "", "", errors.New("down")
			}
			return "claude_max", "default_claude_max_20x", nil
		}}
	run := func() []int64 { calls = nil; s.runOnce(context.Background()); return calls }

	require.Equal(t, []int64{1, 2}, run())
	require.Equal(t, "Ultra", poolAccountPlan(&repo.accounts[0]))
	require.Empty(t, poolAccountPlan(&repo.accounts[1]))
	require.Empty(t, run()) // fresh, and the failure backs off
	now = now.Add(61 * time.Minute)
	require.Equal(t, []int64{2}, run())
	now = now.Add(24 * time.Hour)
	require.Equal(t, []int64{1, 2}, run())
}
