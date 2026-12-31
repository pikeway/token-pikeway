package provider

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// clineModelsFixture answers the public list and the recommended models.
type clineModelsFixture struct {
	recommendedStatus int      // status of the recommended models
	urls              []string // requested addresses in order
}

// Do handles requests without a TLS profile the same way.
func (f *clineModelsFixture) Do(req *http.Request, proxyURL string, id int64, concurrency int) (*http.Response, error) {
	return f.DoWithTLS(req, proxyURL, id, concurrency, nil)
}

// DoWithTLS records the address and selects the matching response.
func (f *clineModelsFixture) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	f.urls = append(f.urls, req.URL.String())
	status, body := http.StatusOK, `{"data":[{"id":"openai/gpt-5.6"}]}`
	if strings.HasSuffix(req.URL.Path, "/recommended-models") {
		status, body = f.recommendedStatus, `{"clinePass":[{"id":"cline-pass/a"}],"free":[{"id":"cline-free/b"}]}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// TestClineModelSyncAddsWalletModels adds subscription and free models only from
// the official host, so a relay never causes the key to leave its address. A
// failed second request keeps the public list.
func TestClineModelSyncAddsWalletModels(t *testing.T) {
	for name, tc := range map[string]struct {
		base   string
		status int
		want   []string
		calls  int
	}{
		"official": {"", http.StatusOK, []string{"cline-free/b", "cline-pass/a", "openai/gpt-5.6"}, 2},
		"failure":  {"", http.StatusBadGateway, []string{"openai/gpt-5.6"}, 2},
		"relay":    {"https://relay.example/v1", http.StatusOK, []string{"openai/gpt-5.6"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			transport := &clineModelsFixture{recommendedStatus: tc.status}
			options := upstreamModelSyncTestConfig()
			catalogue := &ModelCatalogue{Transport: transport, Options: options}
			value := &providercore.Record{ID: 4, Platform: capability.PlatformCline, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{"api_key": "k", "base_url": tc.base}}
			models, err := catalogue.FetchUpstreamSupportedModels(t.Context(), value)
			require.NoError(t, err)
			require.Equal(t, tc.want, models)
			require.Len(t, transport.urls, tc.calls)
		})
	}
}
