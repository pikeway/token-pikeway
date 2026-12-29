package provider

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/imroc/req/v3"
	"github.com/stretchr/testify/require"

	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_privacy_diagnostics_scenario_test.go verifies privacy_client.go and
// pikeway_privacy_diagnostics.go report a header-only challenge after one request.

func TestPikewayPrivacyHeaderOnlyChallenge(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("cf-mitigated", "challenge")
				w.WriteHeader(status)
				_, _ = w.Write([]byte("blocked"))
			}))
			t.Cleanup(server.Close)
			client := openai.PrivacyClient{Endpoints: openai.PrivacyEndpoints{Settings: server.URL}}
			mode := client.DisableOpenAITraining(t.Context(), func(string) (*req.Client, error) {
				return req.C(), nil
			}, "fixture-token", "")
			require.Equal(t, wire.PrivacyModeCFBlocked, mode)
			require.Equal(t, int32(1), calls.Load())
		})
	}
}
