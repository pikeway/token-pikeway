package antigravity

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_cloak_account_track_test.go verifies X-Aicode-Account-Track value
// mapping, trusted Google Cloud Code authority and path matching, exact
// administrator-origin initial-only matching, redirect stripping, dynamic
// endpoint validation, and onboarding/LRO header placement.

func TestAccountTrackForMetadataMapping(t *testing.T) {
	prevUnifiedID, prevUnifiedSecret := UnifiedClientID, UnifiedClientSecret
	UnifiedClientID, UnifiedClientSecret = "test-unified-client-id", "test-unified-client-secret"
	t.Cleanup(func() { UnifiedClientID, UnifiedClientSecret = prevUnifiedID, prevUnifiedSecret })
	for _, tc := range []struct {
		name     string
		metadata map[string]any
		unified  bool
		track    string
	}{
		{name: "nil legacy", metadata: nil, unified: false, track: ""},
		{name: "empty legacy", metadata: map[string]any{}, unified: false, track: ""},
		{name: "legacy oauth_client", metadata: map[string]any{"oauth_client": "consumer", "unified": true}, unified: false, track: ""},
		{name: "legacy keyword", metadata: map[string]any{"oauth_client": " LEGACY "}, unified: false, track: ""},
		{name: "unified string", metadata: map[string]any{"oauth_client": "unified"}, unified: true, track: "consumer"},
		{name: "enterprise keyword", metadata: map[string]any{"oauth_client": " Enterprise "}, unified: true, track: "consumer"},
		{name: "gcp keyword", metadata: map[string]any{"oauth_client": "GCP"}, unified: true, track: "consumer"},
		{name: "unified bool", metadata: map[string]any{"unified": true}, unified: true, track: "consumer"},
		{name: "unified client_id", metadata: map[string]any{"client_id": " " + UnifiedClientID + " "}, unified: true, track: "consumer"},
		{name: "business override", metadata: map[string]any{"oauth_client": "unified", "account_track": " BUSINESS "}, unified: true, track: "business"},
		{name: "explicit consumer override", metadata: map[string]any{"oauth_client": "unified", "account_track": "Consumer"}, unified: true, track: "consumer"},
		{name: "invalid track defaults consumer", metadata: map[string]any{"oauth_client": "unified", "account_track": "other"}, unified: true, track: "consumer"},
		{name: "non-string track defaults consumer", metadata: map[string]any{"oauth_client": "unified", "account_track": true}, unified: true, track: "consumer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.unified, IsUnifiedOAuthMetadata(tc.metadata))
			require.Equal(t, tc.track, AccountTrackForMetadata(tc.metadata))
		})
	}
}

func TestIsTrustedCloudCodeTargetAndApplyAccountTrack(t *testing.T) {
	const trustedRPC = "https://cloudcode-pa.googleapis.com/v1internal:fetchAvailableModels"
	for _, tc := range []struct {
		target, host string
		trusted      bool
	}{
		{trustedRPC, "", true},
		{trustedRPC, "DAILY-cloudcode-pa.googleapis.com.:443", true},
		{"https://daily-cloudcode-pa.sandbox.googleapis.com/v1internal/operations/id", "", true},
		{"https://staging.cloudcode-pa.googleapis.com:443/v1internal:loadCodeAssist", "", true},
		{"https://cloudcode-pa.googleapis.com/v1internal", "", true},
		{trustedRPC, "example.com", false},
		{trustedRPC, "cloudcode-pa.googleapis.com/elsewhere", false},
		{trustedRPC, "other@daily-cloudcode-pa.googleapis.com", false},
		{"https://other.example/v1internal:rpc", "cloudcode-pa.googleapis.com", false},
		{"http://cloudcode-pa.googleapis.com/v1internal:rpc", "", false},
		{"https://cloudcode-pa.googleapis.com:8443/v1internal:rpc", "", false},
		{"https://cloudcode-pa.googleapis.com.example/v1internal:rpc", "", false},
		{"https://aicode.googleapis.com/v1internal:rpc", "", false},
		{"https://cloudcode-pa.googleapis.com/v1alpha:rpc", "", false},
		{"https://cloudcode-pa.googleapis.com/v1internalFake:rpc", "", false},
		{"https://cloudcode-pa.googleapis.com/v1internal/%2e%2e/v1alpha:rpc", "", false},
		{"https://cloudcode-pa.googleapis.com/v1internal:rpc/../evil", "", false},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.target, nil)
		if tc.host != "" {
			req.Host = tc.host
		}
		require.Equal(t, tc.trusted, IsTrustedCloudCodeTarget(req.URL, req.Host), "%s host=%s", tc.target, tc.host)
		injected := ApplyAccountTrack(req, AccountTrackBusiness)
		want := ""
		if tc.trusted {
			want = AccountTrackBusiness
		}
		require.Equal(t, tc.trusted, injected)
		require.Equal(t, want, req.Header.Get(AccountTrackHeader))
	}

	for _, badTrack := range []string{"", "invalid", "CONSUMER"} {
		req := httptest.NewRequest(http.MethodPost, trustedRPC, nil)
		require.False(t, ApplyAccountTrack(req, badTrack))
	}
	req := httptest.NewRequest(http.MethodPost, trustedRPC, nil)
	req.Header.Set(AccountTrackHeader, "explicit")
	require.False(t, ApplyAccountTrack(req, AccountTrackConsumer))
	require.Equal(t, "explicit", req.Header.Get(AccountTrackHeader))
	require.False(t, ApplyAccountTrackForEndpoint(nil, AccountTrackConsumer, ""))
}

func TestApplyAccountTrackForEndpointConfiguredOrigin(t *testing.T) {
	const origin = "https://proxy.example.com:8443"
	for _, p := range []string{"/v1alpha:rpc", "/v1internalFake:rpc", "/v1internal/%2e%2e/v1alpha:rpc"} {
		req := httptest.NewRequest(http.MethodPost, origin+p, nil)
		require.False(t, ApplyAccountTrackForEndpoint(req, AccountTrackBusiness, origin))
	}

	req := httptest.NewRequest(http.MethodPost, origin+"/v1internal:rpc", nil)
	require.True(t, ApplyAccountTrackForEndpoint(req, AccountTrackBusiness, origin))
	require.Equal(t, "business", req.Header.Get(AccountTrackHeader))

	// Configured origin is never trusted on redirect, and redirect hops only
	// retain the header on trusted Google Cloud Code targets.
	next := req.Clone(t.Context())
	require.NoError(t, AccountTrackRedirectPolicy(nil)(next, []*http.Request{req}))
	require.Empty(t, next.Header.Get(AccountTrackHeader))

	for _, tc := range []struct {
		name       string
		target, tr string
		host       string
		want       bool
	}{
		{"scheme mismatch", "http://proxy.example.com:8443/v1internal:rpc", origin, "", false},
		{"port mismatch", "https://proxy.example.com/v1internal:rpc", origin, "", false},
		{"port 443 explicit mismatch", "https://proxy.example.com:443/v1internal:rpc", "https://proxy.example.com", "", false},
		{"case insensitive origin", origin + "/v1internal:rpc", "HTTPS://PROXY.EXAMPLE.COM:8443", "", true},
		{"host override differs", origin + "/v1internal:rpc", origin, "other.example.com", false},
		{"userinfo in target", "https://user@proxy.example.com:8443/v1internal:rpc", origin, "", false},
		{"non-loopback plain http rejected even as trustedOrigin", "http://proxy.example.com/v1internal:rpc", "http://proxy.example.com", "", false},
		{"loopback ip http allowed", "http://127.0.0.1:8090/v1internal:rpc", "http://127.0.0.1:8090", "", true},
		{"localhost http allowed", "http://localhost:8090/v1internal:rpc", "http://localhost:8090", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tc.target, nil)
			r.Host = tc.host
			require.Equal(t, tc.want, ApplyAccountTrackForEndpoint(r, AccountTrackBusiness, tc.tr))
		})
	}
}

func TestAccountTrackRedirectPolicyComposition(t *testing.T) {
	const trustedRPC = "https://cloudcode-pa.googleapis.com/v1internal:generateContent"
	req := httptest.NewRequest(http.MethodGet, trustedRPC, nil)
	req.Header.Set(AccountTrackHeader, AccountTrackConsumer)
	guard := AccountTrackRedirectPolicy(nil)
	require.NoError(t, guard(req, make([]*http.Request, 9)))
	require.Equal(t, AccountTrackConsumer, req.Header.Get(AccountTrackHeader))
	require.Error(t, guard(req, make([]*http.Request, 10)))

	req.Header.Set(AccountTrackHeader, AccountTrackConsumer)
	guard = AccountTrackRedirectPolicy(func(next *http.Request, via []*http.Request) error {
		next.Host = "example.com"
		return nil
	})
	require.NoError(t, guard(req, nil))
	require.Empty(t, req.Header.Get(AccountTrackHeader))

	req.Header.Set(AccountTrackHeader, AccountTrackConsumer)
	seenStrippedBeforePolicy := false
	guard = AccountTrackRedirectPolicy(func(next *http.Request, via []*http.Request) error {
		seenStrippedBeforePolicy = next.Header.Get(AccountTrackHeader) == "" && next.Header.Get("X-Other") == "keep"
		return http.ErrUseLastResponse
	})
	next := req.Clone(t.Context())
	next.Header.Set("X-Other", "keep")
	next.URL.Path = "/other:rpc"
	err := guard(next, nil)
	require.ErrorIs(t, err, http.ErrUseLastResponse)
	require.True(t, seenStrippedBeforePolicy)
	require.Empty(t, next.Header.Get(AccountTrackHeader))
}

func TestNormalizeAntigravityAdminOriginConfiguredProxy(t *testing.T) {
	const proxy = "https://proxy.example.com:8443"
	for _, tc := range []struct {
		name, configured, base, host, explicit, want string
	}{
		{name: "configured proxy", configured: proxy, base: proxy, want: "business"},
		{name: "local proxy", configured: "http://127.0.0.1:8090", base: "http://127.0.0.1:8090", want: "business"},
		{name: "trailing slash normalized", configured: proxy + "/", base: proxy, want: "business"},
		{name: "not configured", base: proxy},
		{name: "insecure remote", configured: "http://proxy.example.com", base: "http://proxy.example.com"},
		{name: "different origin", configured: proxy, base: "https://proxy.example.com"},
		{name: "different Host", configured: proxy, base: proxy, host: "other.example.com", want: ""},
		{name: "explicit header", configured: proxy, base: proxy, explicit: "consumer", want: "consumer"},
		{name: "AICode", configured: "https://aicode.googleapis.com", base: "https://aicode.googleapis.com"},
		{name: "businessaicode", configured: "https://businessaicode.googleapis.com", base: "https://businessaicode.googleapis.com"},
		{name: "path rejected", configured: proxy + "/proxy", base: proxy + "/proxy"},
		{name: "query rejected", configured: proxy + "?x=1", base: proxy},
		{name: "userinfo rejected", configured: "https://u:p@proxy.example.com:8443", base: proxy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := NormalizeAntigravityAdminOrigin(tc.configured)
			req := httptest.NewRequest(http.MethodPost, tc.base+"/v1internal:generateContent", nil)
			if tc.host != "" {
				req.Host = tc.host
			}
			if tc.explicit != "" {
				req.Header.Set(AccountTrackHeader, tc.explicit)
			}
			ApplyAccountTrackForEndpoint(req, AccountTrackBusiness, origin)
			require.Equal(t, tc.want, req.Header.Get(AccountTrackHeader))
		})
	}
}

func TestValidateAntigravityDynamicBaseURL(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"https://cloudcode-pa.sandbox.googleapis.com", "https://cloudcode-pa.sandbox.googleapis.com", true},
		{" HTTPS://CLOUDCODE-PA.SANDBOX.GOOGLEAPIS.COM:443/ ", "https://cloudcode-pa.sandbox.googleapis.com", true},
		{"https://cloudcode-pa-eu.googleapis.com", "https://cloudcode-pa-eu.googleapis.com", true},
		{"https://cloudcode-pa.sandbox.googleapis.com:8443", "", false},
		{"http://cloudcode-pa.sandbox.googleapis.com", "", false},
		{"https://127.0.0.1:443", "", false},
		{"https://cloudcode-pa.sandbox.googleapis.com.example.com", "", false},
		{"https://cloudcode-pa.sandbox.googleapis.com/path", "", false},
		{"https://cloudcode-pa.sandbox.googleapis.com?x=1", "", false},
		{"https://cloudcode-pa.sandbox.googleapis.com#frag", "", false},
		{"https://user@cloudcode-pa.sandbox.googleapis.com", "", false},
		{"https://evil.cloudcode-pa..googleapis.com", "", false},
		{"https://-bad.googleapis.com", "", false},
		{"", "", false},
	} {
		got, ok := ValidateAntigravityDynamicBaseURL(tc.raw)
		require.Equal(t, tc.ok, ok, tc.raw)
		require.Equal(t, tc.want, got, tc.raw)
	}

	const daily = "https://daily-cloudcode-pa.googleapis.com"
	require.Equal(t, []string{daily}, AntigravityOnboardingBaseURLs("invalid"))
	require.Equal(t, []string{daily}, AntigravityOnboardingBaseURLs(daily))
	require.Equal(t, []string{"https://cloudcode-pa.sandbox.googleapis.com", daily},
		AntigravityOnboardingBaseURLs("https://cloudcode-pa.sandbox.googleapis.com:443/"))
}

func TestDynamicOnboardingAccountTrackEndToEndOrigins(t *testing.T) {
	const (
		daily    = "https://daily-cloudcode-pa.googleapis.com"
		sandbox  = "https://cloudcode-pa.sandbox.googleapis.com"
		regional = "https://cloudcode-pa-eu.googleapis.com"
	)
	unified := map[string]any{"oauth_client": "unified"}
	for _, tc := range []struct {
		name, discovered, wantBase string
		metadata                   map[string]any
		wantTrack                  string
	}{
		{"sandbox", sandbox, sandbox, unified, "consumer"},
		{"regional", regional, regional, unified, "consumer"},
		{"business explicit port slash", sandbox + ":443/", sandbox, map[string]any{"oauth_client": "unified", "account_track": "business"}, "business"},
		{"legacy", regional, regional, nil, ""},
		{"invalid endpoint falls back to daily", sandbox + ".example.com", daily, unified, "consumer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidates := AntigravityOnboardingBaseURLs(tc.discovered)
			require.Equal(t, tc.wantBase, candidates[0])
			baseURL := candidates[0]
			track := AccountTrackForMetadata(tc.metadata)

			postReq := httptest.NewRequest(http.MethodPost, baseURL+"/v1internal:onboardUser", nil)
			ApplyAccountTrackForEndpoint(postReq, track, baseURL)
			require.Equal(t, tc.wantTrack, postReq.Header.Get(AccountTrackHeader))

			pollReq := httptest.NewRequest(http.MethodGet, baseURL+"/v1internal/operations/onboard", nil)
			ApplyAccountTrackForEndpoint(pollReq, track, baseURL)
			require.Equal(t, tc.wantTrack, pollReq.Header.Get(AccountTrackHeader))
		})
	}
	require.ErrorIs(t, AntigravityNoRedirectPolicy(nil, nil), http.ErrUseLastResponse)
}
