package pikeway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type quotaStoreStub struct {
	limits map[int64]map[string]PlatformQuota
	spent  map[string]PlatformSpend
	err    error
	sums   int
	month  time.Time
}

func (s *quotaStoreStub) Limits(context.Context) (map[int64]map[string]PlatformQuota, error) {
	return s.limits, s.err
}

func (s *quotaStoreStub) Replace(_ context.Context, user int64, limits map[string]PlatformQuota) error {
	s.limits = map[int64]map[string]PlatformQuota{user: limits}
	return nil
}

func (s *quotaStoreStub) Spent(_ context.Context, _ int64, _, _, month time.Time) (map[string]PlatformSpend, error) {
	s.sums++
	s.month = month
	return s.spent, s.err
}

func TestPlatformQuotaBlocked(t *testing.T) {
	usd := func(v float64) *float64 { return &v }
	now := time.Date(2026, 12, 29, 23, 0, 0, 0, time.Local)
	store := &quotaStoreStub{spent: map[string]PlatformSpend{"openai": {Daily: 5, Weekly: 5, Monthly: 5}, "gemini": {Monthly: 100}}}
	s := NewPlatformQuotaService(store)
	s.now = func() time.Time { return now }
	require.NoError(t, s.SetUser(t.Context(), 1, map[string]PlatformQuota{
		"openai": {Daily: usd(5)}, "gemini": {Daily: usd(1), Monthly: usd(100)}, "anthropic": {Monthly: usd(10)}, "grok": {Weekly: usd(0)}, "kimi": {},
	}))
	require.NotContains(t, store.limits[1], "kimi")
	want := map[string]string{"openai": "daily", "gemini": "monthly", "grok": "weekly"}
	require.Equal(t, want, s.Blocked(t.Context(), 1))
	require.Equal(t, 1, store.month.Day())
	require.Nil(t, s.Blocked(t.Context(), 2), "users without limits cost no sum")
	require.Equal(t, 1, store.sums)

	// The last known state holds while the database fails, but not past midnight.
	store.err = errors.New("down")
	now = now.Add(time.Minute)
	require.Equal(t, want, s.Blocked(t.Context(), 1))
	now = now.Add(time.Hour)
	require.Equal(t, map[string]string{"grok": "weekly"}, s.Blocked(t.Context(), 1))

	for _, bad := range []map[string]PlatformQuota{{"nope": {Daily: usd(1)}}, {"openai": {Daily: usd(-1)}}} {
		require.ErrorIs(t, s.SetUser(t.Context(), 1, bad), ErrPlatformQuotaInvalid)
	}
}
