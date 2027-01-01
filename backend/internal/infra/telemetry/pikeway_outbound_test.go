package telemetry

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_outbound_test.go covers sensitive-data exclusion and bounded concurrent capture.

func TestPikewayOutboundSafeSnapshot(t *testing.T) {
	log := NewPikewayOutboundLog()
	req := httptest.NewRequest(http.MethodPost, "https://secret-host.example/user-secret?key=query-secret", nil)
	req = req.WithContext(WithPikewayOutboundLog(req.Context(), log))
	req.Header.Set("User-Agent", "client/1.0.0")
	req.Header.Set("Authorization", "Bearer auth-secret")
	req.Header.Set("Cookie", "cookie-secret")
	req.Header.Set("X-Claude-Code-Session-Id", "session-secret")
	req.Header.Set("X-Custom-Token", "custom-secret")
	req.Header.Set("Accept", "Bearer hidden-in-allowed-header")
	req.Header.Set("X-Stainless-OS", "MacOS")
	PikewayHeaderSources(req, "inbound", "user-agent", "x-stainless-os")
	req.Header.Set("X-Stainless-OS", "Linux")
	before := req.Header.Clone()
	req.Header.Set("X-Stainless-Lang", "js")
	PikewayChangedHeaderSources(req, before, "oauth_default")
	done := BeginPikewayOutbound(req, 42, PikewayTransportSelection{TLSBackend: "standard"})
	req.Header.Set("User-Agent", "changed-after-snapshot")
	done(&http.Response{StatusCode: 429, Proto: "HTTP/2.0", TLS: &tls.ConnectionState{Version: tls.VersionTLS13, NegotiatedProtocol: "h2"}}, nil)
	done(nil, errors.New("must not overwrite"))
	out := log.Seal()
	require.Len(t, out.Attempts, 1)
	a := out.Attempts[0]
	require.Equal(t, int64(42), a.ProviderID)
	require.Equal(t, 429, a.Status)
	require.True(t, a.Complete)
	require.Equal(t, "inbound", a.Sources["user-agent"])
	require.Equal(t, "changed_after_source", a.Sources["x-stainless-os"])
	require.Equal(t, "oauth_default", a.Sources["x-stainless-lang"])
	require.Equal(t, []string{"client/1.0.0"}, a.Headers["user-agent"])
	require.Equal(t, "h2", a.ALPN)
	require.True(t, strings.HasPrefix(a.ConfigRevision, "effective-v1:"))
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	for _, secret := range []string{"auth-secret", "cookie-secret", "session-secret", "custom-secret", "query-secret", "secret-host", "user-secret", "hidden-in-allowed-header"} {
		require.NotContains(t, string(raw), secret)
	}
}

func TestPikewayOutboundBoundedAndSealed(t *testing.T) {
	log := NewPikewayOutboundLog()
	ctx := WithPikewayOutboundLog(context.Background(), log)
	var wg sync.WaitGroup
	for range pikewayOutboundLimit + 7 {
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodPost, "https://local.invalid", nil).WithContext(ctx)
			req.Header.Set("User-Agent", strings.Repeat("x", pikewayHeaderLimit+1))
			done := BeginPikewayOutbound(req, 1, PikewayTransportSelection{})
			done(nil, errors.New("Bearer secret-response with private URL"))
		})
	}
	wg.Wait()
	late := NewPikewayOutboundLog()
	req := httptest.NewRequest(http.MethodPost, "https://local.invalid", nil).WithContext(WithPikewayOutboundLog(context.Background(), late))
	done := BeginPikewayOutbound(req, 2, PikewayTransportSelection{})
	sealed := late.Seal()
	done(&http.Response{StatusCode: 200}, nil)
	require.Equal(t, 1, sealed.Incomplete)
	require.False(t, sealed.Attempts[0].Complete)
	require.False(t, late.Seal().Attempts[0].Complete)
	out := log.Seal()
	require.Len(t, out.Attempts, pikewayOutboundLimit)
	require.Equal(t, 7, out.Dropped)
	for _, a := range out.Attempts {
		require.True(t, a.Truncated)
		require.Equal(t, []string{"[omitted: invalid or oversized]"}, a.Headers["user-agent"])
		require.NotContains(t, a.Error, "secret-response")
	}
}
