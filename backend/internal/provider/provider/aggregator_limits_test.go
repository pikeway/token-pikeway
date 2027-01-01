package provider

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// aggregatorHealthStore adds provider pauses to the model cooldown capture.
// Every other provider-wide write fails the test through the nil interface.
type aggregatorHealthStore struct {
	modelNotFoundProviderRepoStub
	pauseReason string // last provider pause reason
}

// SetTempUnschedulable records one provider pause.
func (s *aggregatorHealthStore) SetTempUnschedulable(_ context.Context, _ int64, _ time.Time, reason string) error {
	s.pauseReason = reason
	return nil
}

// TestAggregatorLimitsKeepTheirScope sends recognized limit errors through the
// ordinary error path. A Cline limit stops one wallet or free model, while a
// Command Code window stops the provider.
func TestAggregatorLimitsKeepTheirScope(t *testing.T) {
	for name, tc := range map[string]struct {
		platform, model string
		status          int
		body, scope     string
		stop            bool
	}{
		"cline credits":       {capability.PlatformCline, "openai/gpt-5.6", http.StatusPaymentRequired, `{"error":{"code":"insufficient_credits","message":"no credits"}}`, providercore.ClineCreditsRateLimitKey, false},
		"cline pass":          {capability.PlatformCline, "cline-pass/glm-5.3-flash", http.StatusTooManyRequests, `{"error":{"message":"You have reached your weekly ClinePass limit. Please try again later."}}`, providercore.ClinePassRateLimitKey, false},
		"cline free model":    {capability.PlatformCline, "cline-free/a", http.StatusTooManyRequests, `{"error":{"message":"Free limit reached on model a. Try again in 2h"}}`, "cline-free/a", false},
		"command code window": {capability.PlatformCommandCode, "deepseek/deepseek-v4-flash", http.StatusTooManyRequests, `{"error":{"message":"You have reached your usage limit. Resets in 2h"}}`, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			store := &aggregatorHealthStore{}
			health := newModelHealthObserver(&store.modelNotFoundProviderRepoStub)
			health.Core = providercore.NewHealthService(store, providercore.HealthOptions{})
			health.Models.Health = health.Core
			value := &providercore.Record{ID: 9, Platform: tc.platform, Type: capability.ProviderTypeAPIKey, Status: providercore.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "k"}}
			result := health.ApplyUpstreamError(t.Context(), value, healthTestObservation(t.Context(), tc.status, http.Header{}, []byte(tc.body), tc.model))
			require.Equal(t, tc.stop, result.StopScheduling)
			require.Equal(t, tc.stop, store.pauseReason != "")
			if tc.scope == "" {
				require.Empty(t, store.modelRateLimitCalls)
				return
			}
			require.Len(t, store.modelRateLimitCalls, 1)
			require.Equal(t, tc.scope, store.modelRateLimitCalls[0].scope)
		})
	}
}
