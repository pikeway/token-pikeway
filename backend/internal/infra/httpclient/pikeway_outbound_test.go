package httpclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
)

// pikeway_outbound_test.go exercises redirects and repeated dispatch through the real pool.

func TestPikewayOutboundPoolRedirectAndRetry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/end", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	pool := NewUpstreamPool()
	defer pool.CloseIdleConnections()
	log := telemetry.NewPikewayOutboundLog()
	ctx := telemetry.WithPikewayOutboundLog(context.Background(), log)
	for _, providerID := range []int64{12, 34} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/start", nil)
		require.NoError(t, err)
		req.Header.Set("User-Agent", "test-client/1.0.0")
		resp, err := pool.Do(req, UpstreamRequestOptions{ProviderID: providerID, Isolation: "provider"})
		require.NoError(t, err)
		_, err = io.Copy(io.Discard, resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	out := log.Seal()
	require.Len(t, out.Attempts, 4)
	for i, a := range out.Attempts {
		require.Equal(t, i+1, a.Number)
		require.True(t, a.Complete)
		require.Equal(t, "none", a.Transport.TLSBackend)
		if i%2 == 0 {
			require.Equal(t, 307, a.Status)
		} else {
			require.Equal(t, 429, a.Status)
		}
		if i < 2 {
			require.Equal(t, int64(12), a.ProviderID)
		} else {
			require.Equal(t, int64(34), a.ProviderID)
		}
	}
}
