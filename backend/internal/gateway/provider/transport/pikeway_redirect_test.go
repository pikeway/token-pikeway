package transport

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_redirect_test.go checks that credentials and prompts stay with the
// site they were sent to.

func TestPikewayRedirectKeepsCredentialsOnSite(t *testing.T) {
	for name, tc := range map[string]struct {
		header, from, to string
		follow           bool
	}{
		"other host":              {"x-api-key", "https://relay.example/v1", "https://evil.example/v1", false},
		"bearer to other host":    {"Authorization", "https://relay.example/v1", "https://evil.example/v1", false},
		"own credential header":   {"X-Relay-Token", "https://relay.example/v1", "https://evil.example/v1", false},
		"key in the query":        {"", "https://relay.example/v1?key=secret", "https://evil.example/v1", false},
		"host with same ending":   {"x-api-key", "https://relay.example/v1", "https://evilrelay.example/v1", false},
		"parent domain":           {"x-api-key", "https://api.relay.example/v1", "https://relay.example/v1", false},
		"downgrade":               {"x-api-key", "https://relay.example/v1", "http://relay.example/v1", false},
		"same host":               {"x-api-key", "https://relay.example/v1", "https://RELAY.example/v2", true},
		"subdomain":               {"x-api-key", "https://relay.example/v1", "https://www.relay.example/v1", true},
		"upgrade":                 {"x-api-key", "http://relay.example/v1", "https://relay.example/v1", true},
		"download without secret": {"Accept", "https://relay.example/a.mp4", "https://cdn.example/a.mp4", true},
	} {
		t.Run(name, func(t *testing.T) {
			first, err := http.NewRequest(http.MethodPost, tc.from, nil)
			require.NoError(t, err)
			if tc.header != "" {
				first.Header.Set(tc.header, "value")
			}
			next, err := http.NewRequest(http.MethodPost, tc.to, nil)
			require.NoError(t, err)
			err = pikewayGuardRedirects(&http.Client{}).CheckRedirect(next, []*http.Request{first})
			if tc.follow {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errCredentialRedirect)
			}
		})
	}
}

func TestPikewayRedirectStopsBeforeTheOtherHostIsCalled(t *testing.T) {
	called := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	t.Cleanup(target.Close)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1), http.StatusTemporaryRedirect)
	}))
	t.Cleanup(relay.Close)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, relay.URL, strings.NewReader(`{"prompt":"private"}`))
	require.NoError(t, err)
	req.Header.Set("x-api-key", "secret")

	resp, err := New(nil).Do(req, "", 1, 1)
	if resp != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	require.ErrorIs(t, err, errCredentialRedirect)
	require.NotContains(t, err.Error(), "secret")
	require.False(t, called)
}

func TestPikewayRedirectKeepsTheClientsOwnRule(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://relay.example/", nil)
	require.NoError(t, err)
	own := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	require.ErrorIs(t, pikewayGuardRedirects(own).CheckRedirect(req, []*http.Request{req}), http.ErrUseLastResponse)
	chain := make([]*http.Request, maxRedirects)
	for i := range chain {
		chain[i] = req
	}
	require.Error(t, pikewayGuardRedirects(&http.Client{}).CheckRedirect(req, chain), "the limit of net/http stays")
}
