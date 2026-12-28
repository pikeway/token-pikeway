package provider

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestWindowPairFailurePreservesPartialStats injects combined failure followed
// by one successful single read. It checks retained first-window totals and
// absent second totals, then canceled combined work skipping all single-read
// retries.
func TestWindowPairFailurePreservesPartialStats(t *testing.T) {
	reader := &windowPairReader{failPair: true}
	stats := NewLocalUsageStatistics(reader, nil, LocalUsageStatisticsOptions{})
	a, b := stats.GetWindowPair(context.Background(), 1, time.Now().Add(-time.Hour), time.Now())
	require.EqualValues(t, 1, a.Requests)
	require.Nil(t, b)
	require.Equal(t, 2, reader.singles)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader = &windowPairReader{cancel: cancel}
	stats = NewLocalUsageStatistics(reader, nil, LocalUsageStatisticsOptions{})
	a, b = stats.GetWindowPair(ctx, 1, time.Now(), time.Now())
	require.Nil(t, a)
	require.Nil(t, b)
	require.Zero(t, reader.singles)
}

// windowStartReader records the start of every window read and returns totals
// that identify it.
type windowStartReader struct {
	LocalUsageStats
	starts []time.Time
}

func (r *windowStartReader) GetProviderWindowStats(_ context.Context, _ int64, start time.Time) (*WindowStats, error) {
	r.starts = append(r.starts, start)
	return &WindowStats{Requests: int64(len(r.starts))}, nil
}

// TestSetupTokenUsageHasBothWindows checks that a setup token shows its sampled
// weekly window, that each window gets totals of its own period, and that an
// expired or undated window gets none.
func TestSetupTokenUsageHasBothWindows(t *testing.T) {
	now := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	end, weekly := now.Add(time.Hour), now.Add(48*time.Hour)
	reader := &windowStartReader{}
	stats := NewLocalUsageStatistics(reader, NewOAuthUsageCache(), LocalUsageStatisticsOptions{Now: clock})
	service := NewOAuthUsageService(nil, nil, stats, OAuthUsageOptions{Now: clock})
	record := &Record{ID: 1, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeSetupToken, SessionWindowEnd: &end, Extra: map[string]any{
		"session_window_utilization": 0.1, "passive_usage_7d_utilization": 0.3, "passive_usage_7d_reset": weekly.Unix(),
	}}
	for range 2 {
		usage, err := service.GetUsageForProvider(t.Context(), record, false)
		require.NoError(t, err)
		require.EqualValues(t, 1, usage.FiveHour.WindowStats.Requests)
		require.InDelta(t, 30, usage.SevenDay.Utilization, 1e-9)
		require.EqualValues(t, 2, usage.SevenDay.WindowStats.Requests)
	}
	require.Len(t, reader.starts, 2)
	require.True(t, end.Add(-5*time.Hour).Equal(reader.starts[0]))
	require.True(t, weekly.Add(-7*24*time.Hour).Equal(reader.starts[1]))

	past := now.Add(-time.Minute)
	usage := &UsageInfo{FiveHour: &UsageProgress{}, SevenDay: &UsageProgress{ResetsAt: &past}}
	stats.AddWindowStats(t.Context(), record, usage)
	require.Nil(t, usage.FiveHour.WindowStats)
	require.Nil(t, usage.SevenDay.WindowStats)
	require.Len(t, reader.starts, 2)
}
