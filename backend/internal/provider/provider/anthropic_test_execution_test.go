package provider

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
	"github.com/TokenFlux/TokenRouter/internal/modelcatalog/testkit"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/provider/modelrules"
)

// anthropic_test_execution_test.go checks sampling fields for the final probe
// model across credential families. The controlled lookup verifies group
// forwarding and catalogue conditions while payload assertions protect the
// unrelated output token limit.

// TestAnthropicProbeUsesServiceSamplingCapabilities resolves sampling across
// API-key, OAuth, Vertex, and Bedrock model identities. Temperature presence
// must follow service capability while max_tokens remains unchanged and the
// catalogue view is read once.
func TestAnthropicProbeUsesServiceSamplingCapabilities(t *testing.T) {
	for _, tc := range []struct {
		// kind: provider authentication type; model: selected service model identity.
		kind, model string
		sampling    bool // expected temperature field presence
	}{
		{"apikey", "claude-opus-4-7", false},
		{"oauth", "claude-opus-4-7", false},
		{"service_account", "claude-opus-4-7@default", false},
		{"bedrock", "us.anthropic.claude-opus-4-7", false},
		{"apikey", "claude-sonnet-4-5", true},
		{"apikey", "custom-unknown", true},
	} {
		t.Run(tc.kind+"/"+tc.model, func(t *testing.T) {
			reads := 0
			executor := AnthropicProviderTest{Attributes: func(_ context.Context, value *providercore.Record, groupID int64, model, protocol string) (modelrules.Resolution, error) {
				reads++
				require.Equal(t, int64(59), groupID)
				return testkit.OfflineView().Resolve(value.ModelAttributeTarget(model, protocol), modelcatalog.Attributes{}), nil
			}}
			payload := map[string]any{"temperature": 1, "max_tokens": 256}
			require.NoError(t, executor.applyModelAttributes(t.Context(), &providercore.Record{Platform: "anthropic", Type: tc.kind}, 59, tc.model, payload))
			_, present := payload["temperature"]
			require.Equal(t, tc.sampling, present)
			require.Equal(t, 256, payload["max_tokens"])
			require.Equal(t, 1, reads)
		})
	}
}

// anthropicProbeTransport records the prepared probe and answers with an error
// status, which ends the run before any response parsing.
type anthropicProbeTransport struct {
	httpclient.UpstreamTransport               // embedded unused transport methods
	request                      *http.Request // last probe
	body                         []byte        // last probe body
}

func (p *anthropicProbeTransport) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	p.request = req
	p.body, _ = io.ReadAll(req.Body)
	return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

// TestAnthropicAPIKeyProbeIsPlainOnOfficialAPI requires an ordinary Messages
// request for keys of Anthropic's own API. Relays keep the CLI-style probe.
func TestAnthropicAPIKeyProbeIsPlainOnOfficialAPI(t *testing.T) {
	for base, plain := range map[string]bool{"": true, "https://API.anthropic.com/": true, "https://relay.example": false, "https://api.anthropic.com.example": false} {
		transport := &anthropicProbeTransport{}
		executor := AnthropicProviderTest{Transport: transport, ValidateURL: func(v string) (string, error) { return v, nil }}
		run := NewTestRun(t.Context(), nil, discardTestEvents{})
		err := executor.Execute(run, &providercore.Record{Platform: "anthropic", Type: "apikey", Credentials: map[string]any{"api_key": "k", "base_url": base}}, "claude-sonnet-4-5", "")
		require.Error(t, err)
		require.NotNil(t, transport.request)
		require.Equal(t, plain, transport.request.Header.Get("anthropic-beta") == "", base)
		require.Equal(t, plain, !gjson.GetBytes(transport.body, "system").Exists(), base)
		require.Equal(t, "2023-06-01", transport.request.Header.Get("anthropic-version"))
	}
}

// discardTestEvents accepts probe output that a test does not inspect.
type discardTestEvents struct{}

func (discardTestEvents) Begin(context.Context, bool) error { return nil }

func (discardTestEvents) Emit(context.Context, providercore.TestEvent) error { return nil }
