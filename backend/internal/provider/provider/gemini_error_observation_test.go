package provider

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	acct "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/gemini"
)

// TestGeminiErrorObserverVertexCooldown checks that a Vertex 429 never waits for the
// AI Studio daily reset: shared capacity leaves the provider schedulable, and its own
// limit pauses it for one minute. An API key keeps the daily reset.
func TestGeminiErrorObserverVertexCooldown(t *testing.T) {
	midnight := time.Now().Add(8 * time.Hour).Unix()
	shared := `{"error":{"status":"RESOURCE_EXHAUSTED","message":"Resource exhausted. Please try again later."}}`
	for name, tc := range map[string]struct {
		kind, body string
		want       time.Duration // zero means no cooldown
	}{
		"vertex shared capacity": {capability.ProviderTypeServiceAccount, shared, 0},
		"vertex own limit":       {capability.ProviderTypeServiceAccount, `{"error":{"message":"Quota exceeded"}}`, time.Minute},
		"api key":                {capability.ProviderTypeAPIKey, shared, 8 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			var until time.Time
			observer := &GeminiErrorObserver{
				SetRateLimited: func(_ context.Context, _ int64, at time.Time) error { until = at; return nil },
				ResetTime:      func(body []byte) *int64 { return gemini.ParseGeminiRateLimitResetTime(body, nil) },
				DailyReset:     func() *int64 { return &midnight },
			}
			value := &acct.Record{ID: 1, Platform: capability.PlatformGemini, Type: tc.kind}
			observer.Observe(t.Context(), value, http.StatusTooManyRequests, nil, []byte(tc.body), HealthObservation{})
			if tc.want == 0 {
				require.True(t, until.IsZero())
				return
			}
			require.WithinDuration(t, time.Now().Add(tc.want), until, 3*time.Second)
		})
	}
}
