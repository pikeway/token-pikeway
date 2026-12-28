package provider

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// windowRecoveryStore records window writes and conditional limit recoveries.
type windowRecoveryStore struct {
	HealthStore
	OAuthUsageReader
	clearedScopes []string         // recovered model scopes
	clearedReset  *time.Time       // recovered provider limit reset
	modelScope    string           // last limited model scope
	modelReset    time.Time        // last model limit reset
	modelReason   string           // last model limit reason
	extras        []map[string]any // extra patches in order
}

// GetByID is unused; it resolves the embedded interfaces' shared method.
func (s *windowRecoveryStore) GetByID(context.Context, int64) (*Record, error) {
	return nil, errors.New("unused")
}

func (s *windowRecoveryStore) UpdateSessionWindow(context.Context, int64, *time.Time, *time.Time, string) error {
	return nil
}

func (s *windowRecoveryStore) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	s.extras = append(s.extras, updates)
	return nil
}

func (s *windowRecoveryStore) SetModelRateLimit(_ context.Context, _ int64, scope string, reset time.Time, reason ...string) error {
	s.modelScope, s.modelReset, s.modelReason = scope, reset, reason[0]
	return nil
}

func (s *windowRecoveryStore) ClearModelRateLimitIfObserved(_ context.Context, _ int64, scope string, _ time.Time, _ string) (bool, error) {
	s.clearedScopes = append(s.clearedScopes, scope)
	return true, nil
}

func (s *windowRecoveryStore) ClearRateLimitIfObserved(_ context.Context, _ int64, _, reset time.Time) (bool, error) {
	s.clearedReset = &reset
	return true, nil
}

func (s *windowRecoveryStore) UpdateUsageExtraIfUnchanged(context.Context, UsageObservationVersion, map[string]any) (bool, error) {
	return true, nil
}

func (s *windowRecoveryStore) UpdateUsageSessionWindowEndIfUnchanged(context.Context, UsageObservationVersion, *time.Time, time.Time) (bool, error) {
	return true, nil
}

// fableLimitedRecord returns a Claude provider whose Fable scope is limited for
// the given reason.
func fableLimitedRecord(reason string) *Record {
	now := time.Now()
	value := &Record{ID: 7, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: StatusActive, Schedulable: true}
	SetModelRateLimitSnapshot(value, AnthropicFableRateLimitKey, now.Add(96*time.Hour), reason, now)
	return value
}

func TestUpdateSessionWindowLiftsRecoveredFableLimit(t *testing.T) {
	reading := func(v float64) *float64 { return &v }
	for name, tc := range map[string]struct {
		reason      string
		utilization *float64
		lifted      bool
	}{
		"recovered window":  {AnthropicFableWindowReason, reading(0.02), true},
		"near exhaustion":   {AnthropicFableWindowReason, reading(0.96), false},
		"no reading":        {AnthropicFableWindowReason, nil, false},
		"credits required":  {AnthropicFableCreditsReason, reading(0.02), false},
		"threshold setting": {`{"source":"threshold"}`, reading(0.02), false},
	} {
		t.Run(name, func(t *testing.T) {
			store := &windowRecoveryStore{}
			health := NewHealthService(store, HealthOptions{SessionWindows: store})
			health.UpdateSessionWindow(t.Context(), fableLimitedRecord(tc.reason), SessionWindowObservation{Status: "allowed", FableUtilization: tc.utilization})
			require.Equal(t, tc.lifted, len(store.clearedScopes) == 1)
		})
	}
}

func TestUpdateSessionWindowKeepsLiveWeeklyReadings(t *testing.T) {
	store := &windowRecoveryStore{}
	health := NewHealthService(store, HealthOptions{SessionWindows: store})
	value := &Record{ID: 8, Extra: map[string]any{
		"passive_usage_7d_utilization": 0.4, "passive_usage_7d_reset": float64(time.Now().Add(-time.Hour).Unix()),
		"passive_usage_7d_oi_utilization": 1.0, "passive_usage_7d_oi_reset": float64(time.Now().Add(time.Hour).Unix()),
	}}
	health.UpdateSessionWindow(t.Context(), value, SessionWindowObservation{Status: "allowed"})
	require.Equal(t, map[string]any{
		"session_window_utilization":   nil,
		"passive_usage_7d_utilization": nil,
		"passive_usage_7d_reset":       nil,
	}, store.extras[0])
}

func TestApplyFableCreditsRequired(t *testing.T) {
	now := time.Now()
	store := &windowRecoveryStore{}
	health := NewHealthService(store, HealthOptions{Now: func() time.Time { return now }})
	reset := now.Add(48 * time.Hour)
	health.ApplyFableCreditsRequired(t.Context(), &Record{ID: 9}, &reset)
	require.Equal(t, AnthropicFableRateLimitKey, store.modelScope)
	require.Equal(t, AnthropicFableCreditsReason, store.modelReason)
	require.Equal(t, reset, store.modelReset)

	health.ApplyFableCreditsRequired(t.Context(), &Record{ID: 9}, nil)
	require.Equal(t, now.Add(DefaultRateLimit429CooldownSeconds*time.Second), store.modelReset)
}

func TestFreshUsageLiftsAnthropicLimits(t *testing.T) {
	limitedAt, reset := time.Now().Add(-time.Hour), time.Now().Add(80*time.Hour)
	window := func(utilization float64, reported bool) anthropic.ClaudeUsageWindow {
		return anthropic.ClaudeUsageWindow{Utilization: utilization, Reported: reported}
	}
	for name, tc := range map[string]struct {
		five, seven anthropic.ClaudeUsageWindow
		cached      bool
		lifted      bool
	}{
		"both available":    {five: window(0, true), seven: window(12, true), lifted: true},
		"weekly exhausted":  {five: window(0, true), seven: window(100, true)},
		"weekly unreported": {five: window(0, true), seven: window(0, false)},
		"cached reading":    {five: window(0, true), seven: window(12, true), cached: true},
	} {
		t.Run(name, func(t *testing.T) {
			store := &windowRecoveryStore{}
			response := &anthropic.ClaudeUsageResponse{FiveHour: tc.five, SevenDay: tc.seven}
			response.SevenDayOverageIncluded = anthropic.ClaudeUsageWindow{Utilization: 1, ResetsAt: reset.UTC().Format(time.RFC3339)}
			cache := NewOAuthUsageCache()
			stats := NewLocalUsageStatistics(usageBatchStatisticsFixture{}, cache, LocalUsageStatisticsOptions{Now: time.Now, Log: t.Logf})
			service := NewOAuthUsageService(store, cache, stats, OAuthUsageOptions{Anthropic: func(context.Context, *Record) (*anthropic.ClaudeUsageResponse, error) {
				return response, nil
			}})
			value := fableLimitedRecord(AnthropicFableWindowReason)
			value.RateLimitedAt, value.RateLimitResetAt = &limitedAt, &reset
			if tc.cached {
				cache.StoreAPI(value.ID, &OAuthAPIUsageCache{Identity: UsageCacheIdentity(value), Response: response, Timestamp: time.Now()})
			}
			_, err := service.GetUsageForProvider(t.Context(), value, false)
			require.NoError(t, err)
			require.Equal(t, tc.lifted, store.clearedReset != nil)
			require.Equal(t, !tc.cached, len(store.clearedScopes) == 1)
		})
	}
}

// TestUpdateSessionWindowSamplesWithoutStatus stores the weekly windows of a
// response that reports no five-hour status.
func TestUpdateSessionWindowSamplesWithoutStatus(t *testing.T) {
	store := &windowRecoveryStore{}
	health := NewHealthService(store, HealthOptions{SessionWindows: store})
	health.UpdateSessionWindow(t.Context(), &Record{ID: 7}, SessionWindowObservation{Passive: map[string]any{"passive_usage_7d_utilization": 0.4}})
	require.Len(t, store.extras, 1)
	require.Equal(t, 0.4, store.extras[0]["passive_usage_7d_utilization"])
}
