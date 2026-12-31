package provider

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// TestApplyCommandCodeLimit checks the scope and the end of each pause. A window
// without any known reset stays with the ordinary rate-limit rules.
func TestApplyCommandCodeLimit(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	reset := now.Add(90 * time.Minute)
	full := 100.0
	for name, tc := range map[string]struct {
		observation   CommandCodeLimitObservation
		limits        []usageview.UpstreamUsageLimit
		handled, stop bool
		scope         string
		until         time.Time
	}{
		"stated window":  {CommandCodeLimitObservation{Window: true, ResetAfter: time.Hour}, nil, true, true, "", now.Add(time.Hour)},
		"window reading": {CommandCodeLimitObservation{Window: true}, []usageview.UpstreamUsageLimit{{Name: "5h", Used: &full, ResetAt: &reset}}, true, true, "", reset},
		"unknown window": {CommandCodeLimitObservation{Window: true}, nil, false, false, "", time.Time{}},
		"model spend":    {CommandCodeLimitObservation{Spend: true, Model: "glm-5", ResetAfter: time.Hour}, nil, true, false, "glm-5", now.Add(time.Hour)},
		"member spend":   {CommandCodeLimitObservation{Spend: true, ResetAfter: 10 * time.Hour}, nil, true, true, "", now.Add(commandCodeSpendRecheck)},
	} {
		t.Run(name, func(t *testing.T) {
			store := &aggregatorLimitStore{}
			health := NewHealthService(store, HealthOptions{Now: func() time.Time { return now }})
			value := codingPlanTestProvider(capability.PlatformCommandCode)
			if tc.limits != nil {
				attachUsageMonitorLimits(value, now, tc.limits)
			}
			tc.observation.Reason = "command_code_limit"
			handled, stop := health.ApplyCommandCodeLimit(t.Context(), value, tc.observation)
			require.Equal(t, tc.handled, handled)
			require.Equal(t, tc.stop, stop)
			require.Equal(t, tc.scope, store.scope)
			require.Equal(t, tc.stop, store.account)
			require.Equal(t, tc.until, store.until)
			if tc.observation.Window && tc.stop {
				require.Equal(t, UsageWindowReason(UsageMonitorIdentityFingerprint(value)), store.reason)
			}
		})
	}
}
