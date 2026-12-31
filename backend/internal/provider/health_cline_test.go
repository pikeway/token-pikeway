package provider

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// aggregatorLimitStore records the pauses written for one limit.
type aggregatorLimitStore struct {
	HealthStore
	scope, reason string    // written model scope and pause reason
	until         time.Time // pause end
	account       bool      // whole-provider pause written
	err           error     // returned write failure
}

// SetModelRateLimit records a model pause.
func (s *aggregatorLimitStore) SetModelRateLimit(_ context.Context, _ int64, scope string, reset time.Time, reason ...string) error {
	s.scope, s.until, s.reason = scope, reset, reason[0]
	return s.err
}

// SetTempUnschedulable records a provider pause.
func (s *aggregatorLimitStore) SetTempUnschedulable(_ context.Context, _ int64, until time.Time, reason string) error {
	s.account, s.until, s.reason = true, until, reason
	return s.err
}

func TestClineWalletRateLimitKey(t *testing.T) {
	require.Equal(t, ClinePassRateLimitKey, ClineWalletRateLimitKey("cline-pass/glm-5.3-flash"))
	require.Equal(t, ClineCreditsRateLimitKey, ClineWalletRateLimitKey("deepseek/deepseek-v4-flash"))
	require.Empty(t, ClineWalletRateLimitKey("cline-free/some-model"))
	require.Empty(t, ClineWalletRateLimitKey(""))
}

// TestApplyClineLimitScopes checks which models each limit stops and for how
// long. The weekly window has a known reset in the usage reading.
func TestApplyClineLimitScopes(t *testing.T) {
	now := time.Now()
	reset := now.Add(50 * time.Hour)
	for name, tc := range map[string]struct {
		observation ClineLimitObservation
		scope       string
		wait        time.Duration
	}{
		"credits":          {ClineLimitObservation{Model: "openai/gpt-5.6", Credits: true}, ClineCreditsRateLimitKey, BalanceCooldownDuration(0)},
		"free model":       {ClineLimitObservation{Model: "cline-free/a", FreeModel: true, ResetAfter: 2 * time.Hour}, "cline-free/a", 2 * time.Hour},
		"known window":     {ClineLimitObservation{Model: "cline-pass/a", Window: "7d"}, ClinePassRateLimitKey, 50 * time.Hour},
		"unknown window":   {ClineLimitObservation{Model: "cline-pass/a", Window: "monthly"}, ClinePassRateLimitKey, clinePassMonthlyRecheck},
		"model not known":  {ClineLimitObservation{Wallet: ClineCreditsRateLimitKey}, ClineCreditsRateLimitKey, clineLimitRecheck},
		"wallet of others": {ClineLimitObservation{Model: "openai/gpt-5.6", Window: "7d"}, ClineCreditsRateLimitKey, clineLimitRecheck},
	} {
		t.Run(name, func(t *testing.T) {
			store := &aggregatorLimitStore{}
			health := NewHealthService(store, HealthOptions{Now: func() time.Time { return now }})
			value := &Record{ID: 3, Platform: capability.PlatformCline, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{"api_key": "k"}}
			attachUsageMonitorLimits(value, now, []usageview.UpstreamUsageLimit{{Name: "7d", ResetAt: &reset}})
			tc.observation.Reason, tc.observation.Message = "cline_limit", "used up"
			require.True(t, health.ApplyClineLimit(t.Context(), value, tc.observation))
			require.Equal(t, tc.scope, store.scope)
			require.WithinDuration(t, now.Add(tc.wait), store.until, 0)
			require.Equal(t, "cline_limit: used up", store.reason)
			require.False(t, store.account)
			require.False(t, value.ModelRateLimitAllows([]string{tc.scope}))
		})
	}
}

func TestApplyClineLimitLeavesUnknownOrFailedWrites(t *testing.T) {
	value := &Record{ID: 3, Platform: capability.PlatformCline}
	require.False(t, NewHealthService(&aggregatorLimitStore{}, HealthOptions{}).ApplyClineLimit(t.Context(), value, ClineLimitObservation{FreeModel: true}))
	failing := NewHealthService(&aggregatorLimitStore{err: errors.New("down")}, HealthOptions{})
	require.False(t, failing.ApplyClineLimit(t.Context(), value, ClineLimitObservation{Model: "openai/a"}))
}
