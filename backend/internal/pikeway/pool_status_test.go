package pikeway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/egress"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
	"github.com/TokenFlux/TokenRouter/internal/usage"
)

// pool_status_test.go covers what customers may see and when quota is refreshed.

type poolSettingStub struct{ vals map[string]string }

func (s *poolSettingStub) Set(ctx context.Context, key, value string) error {
	s.vals[key] = value
	return nil
}
func (s *poolSettingStub) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := s.vals[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type poolAccountsStub map[int64][]provider.Record

func (s poolAccountsStub) ListAllWithFilters(ctx context.Context, platform, accountType, status, search string, groupID int64, privacyMode string) ([]provider.Record, error) {
	return s[groupID], nil
}

type poolGroupsStub []routing.Group

func (s poolGroupsStub) ListActive(ctx context.Context) ([]routing.Group, error) { return s, nil }
func (s poolGroupsStub) GetAvailableGroups(ctx context.Context, userID int64) ([]routing.Group, error) {
	return s, nil
}

type poolLoadStub map[int64]*scheduler.ProviderLoadInfo

func (s poolLoadStub) GetProvidersLoadBatch(ctx context.Context, accounts []scheduler.ProviderWithConcurrency) (map[int64]*scheduler.ProviderLoadInfo, error) {
	return s, nil
}

func TestPoolStatus_ForUser_OnlyOptedInGroups_Sanitized(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	later := now.Add(30 * time.Minute)
	fiveHourEnd := now.Add(2 * time.Hour)
	groups := poolGroupsStub{{ID: 1, Name: "claude-max"}, {ID: 2, Name: "hidden"}}
	settings := &poolSettingStub{vals: map[string]string{SettingKeyPoolStatusVisibleGroups: "[1]"}}
	accounts := poolAccountsStub{
		1: {
			// Listed out of id order on purpose: numbering follows ascending id.
			{ID: 30, Name: "bob@example.com", Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, Schedulable: true, Concurrency: 2, RateLimitResetAt: &later},
			{ID: 10, Name: "alice@example.com", Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, Schedulable: true, Concurrency: 2,
				SessionWindowEnd: &fiveHourEnd, Extra: map[string]any{"session_window_utilization": 0.42}},
			{ID: 20, Name: "off", Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: provider.StatusDisabled, Schedulable: true},
			{ID: 40, Name: "broken", Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeSetupToken, Status: provider.StatusError, Schedulable: true},
		},
		2: {{ID: 99, Name: "secret", Platform: capability.PlatformOpenAI, Status: provider.StatusActive, Schedulable: true}},
	}
	s := &PoolStatusService{accounts: accounts, groups: groups, settings: settings, users: groups,
		load: poolLoadStub{10: {ProviderID: 10, CurrentConcurrency: 2, WaitingCount: 1}}, now: func() time.Time { return now }}

	got, err := s.ForUser(context.Background(), 7)
	require.NoError(t, err)
	require.Len(t, got, 1)
	g := got[0]
	require.Equal(t, int64(1), g.ID)
	require.Equal(t, PoolStatusSummary{Total: 3, Busy: 1, Cooling: 1, Unavailable: 1}, g.Summary)

	require.Equal(t, 1, g.Accounts[0].Number) // id 10
	require.Equal(t, PoolStateBusy, g.Accounts[0].State)
	require.Equal(t, 1, g.Accounts[0].Waiting)
	require.Len(t, g.Accounts[0].Windows, 1)
	require.Equal(t, "5h", g.Accounts[0].Windows[0].Name)
	require.InDelta(t, 42, g.Accounts[0].Windows[0].UsedPercent, 0.001)

	require.Equal(t, PoolStateCooling, g.Accounts[1].State) // id 30
	require.Equal(t, PoolReasonRateLimited, g.Accounts[1].Reason)
	require.Equal(t, later, *g.Accounts[1].Until)

	require.Equal(t, PoolStateUnavailable, g.Accounts[2].State) // id 40
	require.Equal(t, "subscription", g.Accounts[2].Kind)

	raw, err := json.Marshal(got)
	require.NoError(t, err)
	for _, leak := range []string{"alice", "bob", "broken", "secret", `"id":10`, `"id":30`, `"id":40`} {
		require.False(t, strings.Contains(string(raw), leak), "response leaks %q: %s", leak, raw)
	}
}

func TestPoolStatus_NothingVisibleByDefault(t *testing.T) {
	groups := poolGroupsStub{{ID: 1, Name: "g"}}
	for _, v := range []map[string]string{{}, {SettingKeyPoolStatusVisibleGroups: "not json"}} {
		s := &PoolStatusService{accounts: poolAccountsStub{1: {{ID: 1, Status: provider.StatusActive}}}, groups: groups,
			settings: &poolSettingStub{vals: v}, users: groups, now: time.Now}
		got, err := s.ForUser(context.Background(), 1)
		require.NoError(t, err)
		require.Empty(t, got)
	}
}

func TestPoolStatus_SetGroupVisible(t *testing.T) {
	settings := &poolSettingStub{vals: map[string]string{SettingKeyPoolStatusVisibleGroups: "[2,3]"}}
	// Group 2 is no longer active: any write drops it.
	s := &PoolStatusService{groups: poolGroupsStub{{ID: 1}, {ID: 3}}, settings: settings, now: time.Now}
	require.NoError(t, s.SetGroupVisible(context.Background(), 1, true))
	require.Equal(t, "[1,3]", settings.vals[SettingKeyPoolStatusVisibleGroups])
	require.ErrorIs(t, s.SetGroupVisible(context.Background(), 9, true), ErrPoolStatusUnknownGroup)
	require.Equal(t, "[1,3]", settings.vals[SettingKeyPoolStatusVisibleGroups])

	opts, err := s.GroupOptions(context.Background())
	require.NoError(t, err)
	require.Equal(t, []PoolStatusGroupOption{{ID: 1, Visible: true}, {ID: 3, Visible: true}}, opts)

	require.NoError(t, s.SetGroupVisible(context.Background(), 3, false))
	require.Equal(t, "[1]", settings.vals[SettingKeyPoolStatusVisibleGroups])
}

func TestPoolAccountState(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	past, soon, later := now.Add(-time.Minute), now.Add(5*time.Minute), now.Add(time.Hour)
	cases := []struct {
		name   string
		a      provider.Record
		state  string
		reason string
		until  *time.Time
	}{
		{"ok", provider.Record{Status: provider.StatusActive, Schedulable: true}, PoolStateAvailable, "", nil},
		{"admin paused", provider.Record{Status: provider.StatusActive}, PoolStatePaused, "", nil},
		{"expired", provider.Record{Status: provider.StatusActive, Schedulable: true, AutoPauseOnExpired: true, ExpiresAt: &past}, PoolStateUnavailable, PoolReasonExpired, nil},
		{"old rest is over", provider.Record{Status: provider.StatusActive, Schedulable: true, RateLimitResetAt: &past}, PoolStateAvailable, "", nil},
		{"latest rest wins", provider.Record{Status: provider.StatusActive, Schedulable: true, OverloadUntil: &soon, TempUnschedulableUntil: &later}, PoolStateCooling, PoolReasonTemporary, &later},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, reason, until := poolAccountState(&tc.a, now)
			require.Equal(t, tc.state, state)
			require.Equal(t, tc.reason, reason)
			require.Equal(t, tc.until, until)
		})
	}
}

func TestPoolWindows_PastResetIsZero(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ended := now.Add(-time.Minute)
	a := &provider.Record{Platform: capability.PlatformAnthropic, SessionWindowEnd: &ended, Extra: map[string]any{
		"session_window_utilization":   0.9,
		"passive_usage_7d_utilization": 0.25,
		"passive_usage_7d_reset":       float64(now.Add(48 * time.Hour).Unix()),
	}}
	w := poolWindows(a, now)
	require.Len(t, w, 2)
	require.Equal(t, "5h", w[0].Name)
	require.Zero(t, w[0].UsedPercent)
	require.Nil(t, w[0].ResetsAt)
	require.True(t, w[0].Reset)
	require.False(t, w[1].Reset)
	require.Equal(t, "7d", w[1].Name)
	require.InDelta(t, 25, w[1].UsedPercent, 0.001)
	require.NotNil(t, w[1].ResetsAt)
}

// A fresh account reports 0% everywhere; the windows must still show.
func TestPoolWindows_AnthropicZeroUsageShown(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	a := &provider.Record{Platform: capability.PlatformAnthropic, Extra: map[string]any{
		"session_window_utilization":   float64(0),
		"passive_usage_7d_utilization": float64(0),
		"passive_usage_7d_reset":       float64(now.Add(44 * time.Hour).Unix()),
	}}
	w := poolWindows(a, now)
	require.Len(t, w, 2)
	require.Equal(t, "5h", w[0].Name)
	require.Nil(t, w[0].ResetsAt)
	require.Equal(t, "7d", w[1].Name)
	require.Zero(t, w[1].UsedPercent)
	require.NotNil(t, w[1].ResetsAt)

	require.Empty(t, poolWindows(&provider.Record{Platform: capability.PlatformAnthropic}, now))
}

type poolUsageStub struct{ starts []time.Time }

func (s *poolUsageStub) GetProviderWindowStats(ctx context.Context, accountID int64, start time.Time) (*usage.ProviderStats, error) {
	s.starts = append(s.starts, start)
	return &usage.ProviderStats{Requests: 4, Tokens: 86300, Cost: 0.33, UserCost: 0.33}, nil
}

func TestPoolStatus_WindowUsage_ExclusiveGroupsOnly(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	end5h, end7d := now.Add(2*time.Hour), now.Add(44*time.Hour)
	acc := provider.Record{ID: 10, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, Schedulable: true,
		SessionWindowEnd: &end5h, Extra: map[string]any{
			"session_window_utilization":      0.01,
			"passive_usage_7d_utilization":    float64(0),
			"passive_usage_7d_reset":          float64(end7d.Unix()),
			"passive_usage_7d_oi_utilization": float64(0),
			"passive_usage_7d_oi_reset":       float64(end7d.Unix()),
		}}
	groups := poolGroupsStub{{ID: 1, Name: "own", IsExclusive: true}, {ID: 2, Name: "public"}}
	usage := &poolUsageStub{}
	s := &PoolStatusService{accounts: poolAccountsStub{1: {acc}, 2: {acc}}, groups: groups, users: groups, usage: usage,
		settings: &poolSettingStub{vals: map[string]string{SettingKeyPoolStatusVisibleGroups: "[1,2]"}},
		now:      func() time.Time { return now }}
	got, err := s.ForUser(context.Background(), 7)
	require.NoError(t, err)

	w := got[0].Accounts[0].Windows
	require.Len(t, w, 3)
	for _, i := range []int{0, 1} {
		require.Equal(t, int64(4), *w[i].Requests)
		require.Equal(t, int64(86300), *w[i].Tokens)
	}
	require.Nil(t, w[2].Requests) // 7d_oi: totals are not per model
	require.Len(t, usage.starts, 2)
	require.True(t, usage.starts[0].Equal(end5h.Add(-5*time.Hour)))
	require.True(t, usage.starts[1].Equal(end7d.Add(-7*24*time.Hour)))

	for _, w := range got[1].Accounts[0].Windows {
		require.Nil(t, w.Requests)
		require.Nil(t, w.Tokens)
	}
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "cost")
}

func TestPoolStatus_RefreshesEndedWindowsHourly(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	past, future, proxyID := now.Add(-time.Hour), now.Add(time.Hour), int64(5)
	acc := func(id int64, end time.Time) provider.Record {
		return provider.Record{ID: id, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, SessionWindowEnd: &end}
	}
	noProxy, proxied, token, broken := acc(3, past), acc(4, past), acc(5, past), acc(6, past)
	noProxy.ProxyID = &proxyID // set but not loaded: must not go out directly
	proxied.ProxyID, proxied.Proxy = &proxyID, &egress.Proxy{ID: proxyID}
	token.Type = capability.ProviderTypeSetupToken
	broken.Status = provider.StatusError
	pool := []provider.Record{acc(1, past), acc(2, future), noProxy, proxied, token, broken}

	asked := make(chan int64, 10)
	s := &PoolStatusService{refresh: func(ctx context.Context, id int64, _ bool) error { asked <- id; return nil }}
	next := func() int64 {
		select {
		case id := <-asked:
			return id
		case <-time.After(5 * time.Second):
			t.Fatal("no refresh")
			return 0
		}
	}
	s.refreshEnded(pool, now)
	require.Equal(t, int64(1), next())
	require.Equal(t, int64(4), next())

	// Within the hour nothing is due; after it both are asked again, so the
	// next id received is 1 only if the middle call asked nobody.
	s.refreshEnded(pool, now.Add(59*time.Minute))
	s.refreshEnded(pool[:1], now.Add(61*time.Minute))
	require.Equal(t, int64(1), next())
	require.Never(t, func() bool { return len(asked) > 0 }, 100*time.Millisecond, 10*time.Millisecond)
}
