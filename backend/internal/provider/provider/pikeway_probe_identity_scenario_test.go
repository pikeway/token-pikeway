package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_probe_identity_scenario_test.go verifies generic API-key Responses probes
// omit synthetic Codex identity while retaining API-key authentication.
// It exercises text_apikey_test_adaptive.go through the shared native HTTP exchange.

func TestPikewayAdaptiveResponsesProbeOmitsCodexIdentity(t *testing.T) {
	for _, platform := range []string{capability.PlatformKimi, capability.PlatformZhipu, capability.PlatformDeepseek} {
		t.Run(platform, func(t *testing.T) {
			observed := make(chan http.Header, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				observed <- r.Header.Clone()
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_probe\",\"status\":\"completed\",\"output\":[]}}\n\n"))
			}))
			t.Cleanup(server.Close)
			value := &providercore.Record{
				ID: 42, Platform: platform, Type: capability.ProviderTypeAPIKey,
				Credentials: map[string]any{"api_key": "fixture-key", "base_url": server.URL},
			}
			transport := &openCodeProbeTransport{send: func(r *http.Request) (*http.Response, error) {
				require.Equal(t, server.Listener.Addr().String(), r.URL.Host)
				body, err := r.GetBody()
				require.NoError(t, err)
				r.Body = body
				return server.Client().Do(r)
			}}
			executor := &NativeProtocolTest{
				Transport:   transport,
				ValidateURL: func(string) (string, error) { return server.URL, nil },
			}
			run := NewTestRun(t.Context(), nil, &imageProbeSink{})
			defer run.Cancel()
			err := executor.executeAdaptiveEndpoint(run, value, "fixture-model", "hello", "fixture-key", protocol.ProtocolOpenAIResponses)
			require.NoError(t, err)
			headers := <-observed
			require.Equal(t, "Bearer fixture-key", headers.Get("Authorization"))
			require.Equal(t, "application/json", headers.Get("Content-Type"))
			for _, name := range []string{"originator", "version", "X-Codex-Window-ID"} {
				require.Empty(t, headers.Get(name), name)
			}
			require.NotContains(t, headers.Get("User-Agent"), "codex")
		})
	}
}
