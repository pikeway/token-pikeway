package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// provider_management_test.go verifies the assembled privacy req client factory
// sends Firefox TLS/HTTP2/UA identity to ChatGPT privacy and account endpoints.

func TestProvidePrivacyClientFactory_SendsFirefoxIdentity(t *testing.T) {
	factory := providePrivacyClientFactory()
	client, err := factory("")
	require.NoError(t, err)
	require.Contains(t, client.Headers.Get("User-Agent"), "Firefox/120")
	require.NotContains(t, client.Headers.Get("User-Agent"), "Chrome/")
	require.Empty(t, client.Headers.Get("sec-ch-ua"))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("User-Agent"), "Firefox/120")
		require.NotContains(t, r.Header.Get("User-Agent"), "Chrome/")
		require.Empty(t, r.Header.Get("sec-ch-ua"))
		switch r.URL.Path {
		case "/settings":
			require.Equal(t, http.MethodPatch, r.Method)
			require.Equal(t, "cors", r.Header.Get("sec-fetch-mode"))
			_, _ = w.Write([]byte(`{}`))
		case "/accounts":
			_, _ = w.Write([]byte(`{"accounts":{"acct-1":{"account":{"account_id":"acct-1","plan_type":"plus","is_default":true},"entitlement":{"subscription_plan":"plus","expires_at":"2099-01-01T00:00:00Z"}}}}`))
		case "/subscriptions":
			_, _ = w.Write([]byte(`{"plan_type":"plus","active_until":"2099-01-01T00:00:00Z","will_renew":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	privacy := openai.PrivacyClient{Endpoints: openai.PrivacyEndpoints{
		Settings:      server.URL + "/settings",
		Providers:     server.URL + "/accounts",
		Subscriptions: server.URL + "/subscriptions",
	}}
	require.Equal(t, wire.PrivacyModeTrainingOff, privacy.DisableOpenAITraining(t.Context(), factory, "token", ""))
	info := privacy.FetchChatGPTAccountInfo(t.Context(), factory, "token", "", "acct-1")
	require.NotNil(t, info)
	require.Equal(t, "plus", info.PlanType)
	require.Equal(t, "2099-01-01T00:00:00Z", privacy.FetchChatGPTSubscriptionExpiresAt(t.Context(), factory, "token", "", "acct-1"))
}

func TestProvidePrivacyClientFactory_DistinguishesCFChallenge(t *testing.T) {
	for _, tc := range []struct {
		name     string
		header   string
		body     string
		wantMode string
	}{
		{"header challenge", "challenge", `{"detail":"Forbidden"}`, wire.PrivacyModeCFBlocked},
		{"plain forbidden", "", `{"detail":"Forbidden"}`, wire.PrivacyModeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.header != "" {
					w.Header().Set("cf-mitigated", tc.header)
				}
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			privacy := openai.PrivacyClient{Endpoints: openai.PrivacyEndpoints{Settings: server.URL}}
			mode := privacy.DisableOpenAITraining(t.Context(), providePrivacyClientFactory(), "token", "")
			require.Equal(t, tc.wantMode, mode)
		})
	}
}
