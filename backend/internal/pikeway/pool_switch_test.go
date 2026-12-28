package pikeway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pool_switch_test.go covers the customer switch and stored Antigravity quota.

// switchFixture: exclusive group 1 (accounts 10, 20 and 30, the last shared
// with group 2) and public group 2, both visible.
func switchFixture() (*PoolStatusService, poolAccountsStub, *poolSettingStub) {
	groups := poolGroupsStub{{ID: 1, Name: "own", IsExclusive: true}, {ID: 2, Name: "public"}}
	acc := func(id int64, groupIDs ...int64) provider.Record {
		return provider.Record{ID: id, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, Schedulable: true, GroupIDs: groupIDs, Extra: map[string]any{}}
	}
	accounts := poolAccountsStub{1: {acc(10, 1), acc(20, 1), acc(30, 1, 2)}, 2: {acc(30, 1, 2)}}
	settings := &poolSettingStub{vals: map[string]string{SettingKeyPoolStatusVisibleGroups: "[1,2]"}}
	s := &PoolStatusService{accounts: accounts, groups: groups, users: groups, settings: settings, now: time.Now, keySecret: newPoolAccountKeySecret()}
	s.updateExtra = func(_ context.Context, id int64, updates map[string]any) error {
		for _, list := range accounts {
			for i := range list {
				if list[i].ID == id {
					for k, v := range updates {
						list[i].Extra[k] = v
					}
				}
			}
		}
		return nil
	}
	return s, accounts, settings
}

func TestPoolSwitch_OffAndOn(t *testing.T) {
	ctx := context.Background()
	s, accounts, _ := switchFixture()
	require.NoError(t, s.SetGroupUserSwitch(ctx, 1, true))
	got, err := s.ForUser(ctx, 7)
	require.NoError(t, err)
	require.True(t, got[0].Switch)
	require.False(t, got[1].Switch)
	require.Empty(t, got[1].Accounts[0].Key)
	require.True(t, got[0].Accounts[2].Shared)
	key := got[0].Accounts[1].Key

	id, err := s.SwitchAccount(ctx, 7, 1, key, false)
	require.NoError(t, err)
	require.Equal(t, int64(20), id)
	require.False(t, accounts[1][1].IsSchedulable())
	require.True(t, accounts[1][1].Schedulable, "the admin's own switch is untouched")
	require.True(t, accounts[1][0].IsSchedulable())
	require.Equal(t, int64(7), accounts[1][1].Extra[provider.PikewayUserOffByExtraKey])

	got, err = s.ForUser(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, PoolStateUserOff, got[0].Accounts[1].State)
	require.True(t, got[0].Accounts[1].UserOff)
	require.Equal(t, 1, got[0].Summary.Unavailable)

	_, err = s.SwitchAccount(ctx, 7, 1, key, true)
	require.NoError(t, err)
	require.True(t, accounts[1][1].IsSchedulable())
}

func TestPoolSwitch_Refusals(t *testing.T) {
	ctx := context.Background()
	s, accounts, settings := switchFixture()
	key10, key30 := s.poolAccountKey(1, 10), s.poolAccountKey(1, 30)

	_, err := s.SwitchAccount(ctx, 7, 1, key10, false)
	require.ErrorIs(t, err, ErrPoolSwitchNotAllowed, "not granted by default")
	require.ErrorIs(t, s.SetGroupUserSwitch(ctx, 2, true), ErrPoolSwitchNotAllowed, "public group")
	require.NoError(t, s.SetGroupUserSwitch(ctx, 1, true))

	_, err = s.SwitchAccount(ctx, 7, 1, key30, false)
	require.ErrorIs(t, err, ErrPoolSwitchShared)
	_, err = s.SwitchAccount(ctx, 7, 1, s.poolAccountKey(2, 10), false)
	require.ErrorIs(t, err, ErrPoolSwitchNotFound, "a key belongs to one group")
	_, err = s.SwitchAccount(ctx, 7, 1, "", false)
	require.ErrorIs(t, err, ErrPoolSwitchNotFound)

	// An account that became shared while off can still be switched back on.
	accounts[1][2].Extra[provider.PikewayUserOffExtraKey] = true
	_, err = s.SwitchAccount(ctx, 7, 1, key30, true)
	require.NoError(t, err)

	// A user who may not use the group.
	s.users = poolGroupsStub{{ID: 2}}
	_, err = s.SwitchAccount(ctx, 8, 1, key10, false)
	require.ErrorIs(t, err, ErrPoolSwitchNotAllowed)

	// A stored grant does not count once the group is public.
	s.users = poolGroupsStub{{ID: 1}}
	require.Equal(t, "[1]", settings.vals[SettingKeyPoolStatusUserSwitchGroups])
	_, err = s.SwitchAccount(ctx, 7, 1, key10, false)
	require.ErrorIs(t, err, ErrPoolSwitchNotAllowed)
}

func TestPoolSwitch_RevokingOrHidingRestoresAccounts(t *testing.T) {
	ctx := context.Background()
	for name, revoke := range map[string]func(*PoolStatusService) error{
		"revoke": func(s *PoolStatusService) error { return s.SetGroupUserSwitch(ctx, 1, false) },
		"hide":   func(s *PoolStatusService) error { return s.SetGroupVisible(ctx, 1, false) },
	} {
		t.Run(name, func(t *testing.T) {
			s, accounts, settings := switchFixture()
			require.NoError(t, s.SetGroupUserSwitch(ctx, 1, true))
			_, err := s.SwitchAccount(ctx, 7, 1, s.poolAccountKey(1, 10), false)
			require.NoError(t, err)
			require.False(t, accounts[1][0].IsSchedulable())
			require.NoError(t, revoke(s))
			require.True(t, accounts[1][0].IsSchedulable())
			require.Equal(t, "[]", settings.vals[SettingKeyPoolStatusUserSwitchGroups])
		})
	}
}

func TestPoolAntigravityQuota(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	soon, past := now.Add(time.Hour), now.Add(-time.Hour)
	quota := func(percent float64, reset time.Time) *provider.AntigravityModelQuota {
		return &provider.AntigravityModelQuota{Utilization: percent, ResetTime: reset.Format(time.RFC3339)}
	}
	usage := &provider.UsageInfo{AntigravityQuotaSummary: &provider.AntigravityQuotaSummary{
		Gemini:    &provider.AntigravityQuotaGroup{FiveHour: quota(60, past), Weekly: quota(25, soon)},
		ClaudeGPT: &provider.AntigravityQuotaGroup{FiveHour: &provider.AntigravityModelQuota{}},
	}}
	a := &provider.Record{ID: 5, Platform: capability.PlatformAntigravity, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive}
	require.Empty(t, poolWindows(a, now))
	store := func(_ context.Context, _ int64, updates map[string]any) error {
		raw, err := json.Marshal(updates) // as the database returns it
		require.NoError(t, err)
		return json.Unmarshal(raw, &a.Extra)
	}
	require.NoError(t, storePoolAntigravityQuota(context.Background(), store, 5, usage, now))
	require.Equal(t, []PoolStatusWindow{
		{Name: "5h", Scope: "gemini", Reset: true},
		{Name: "7d", Scope: "gemini", UsedPercent: 25, ResetsAt: &soon},
		{Name: "5h", Scope: "3p"},
	}, poolWindows(a, now))

	// No answer: the old figures stay.
	require.Error(t, storePoolAntigravityQuota(context.Background(), store, 5, &provider.UsageInfo{ErrorCode: "x"}, now))
	require.Len(t, poolWindows(a, now), 3)

	asked := make(chan int64, 10)
	s := &PoolStatusService{refresh: func(_ context.Context, id int64, antigravity bool) error {
		require.True(t, antigravity)
		asked <- id
		return nil
	}}
	s.refreshEnded([]provider.Record{*a}, now.Add(9*time.Minute))
	require.Never(t, func() bool { return len(asked) > 0 }, 50*time.Millisecond, 10*time.Millisecond)
	s.refreshEnded([]provider.Record{*a}, now.Add(10*time.Minute))
	s.refreshEnded([]provider.Record{*a}, now.Add(11*time.Minute)) // still being asked
	require.Eventually(t, func() bool { return len(asked) == 1 }, time.Second, 10*time.Millisecond)
	require.Never(t, func() bool { return len(asked) > 1 }, 50*time.Millisecond, 10*time.Millisecond)
}
