package generatecontent_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/generatecontent"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_vertex_scenario_test.go covers gemini_request.go, gemini_exchange.go and gemini_converted.go.

// TestGeminiVertexAPIKeyForward exercises native and converted protocols with no
// token dependency, preserving usage and selecting Express or regional URLs.
func TestGeminiVertexAPIKeyForward(t *testing.T) {
	for _, project := range []string{"", "my-project"} {
		for _, source := range []protocol.ProtocolID{protocol.ProtocolGeminiGenerateContent, protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAIResponses} {
			t.Run(project+"/"+string(source), func(t *testing.T) {
				stub := &geminiCompatHTTPUpstreamStub{response: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15}}`))}}
				svc := newGeminiFixture(geminiDependencies{cfg: &generatecontent.Options{}, httpUpstream: stub})
				value := gatewayprovider.NewExecutionProvider(&providercore.Record{
					ID: 811, Platform: capability.PlatformGemini, Type: capability.ProviderTypeServiceAccount,
					Credentials: map[string]any{"auth_mode": "apikey", "api_key": "vertex-test-key", "project_id": project, "location": "us-central1"},
				})
				c, w := newAntigravityCompatContext(http.MethodPost, "/v1/messages", nil)
				boundary := gatewayexchange.NewGoogleBoundary(c, svc.Options, false)
				var result *gatewayexecution.NativeResult
				var err error
				if source == protocol.ProtocolGeminiGenerateContent {
					result, err = svc.ForwardNative(t.Context(), boundary, value, "gemini-2.5-flash", "generateContent", false, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
					require.NoError(t, err)
				} else {
					body := []byte(`{"model":"gemini-2.5-flash","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`)
					if source == protocol.ProtocolOpenAIResponses {
						body = []byte(`{"model":"gemini-2.5-flash","input":"hello"}`)
					}
					result, err = svc.ForwardConverted(t.Context(), boundary, value, source, body)
					require.NoError(t, err)
				}
				require.NotNil(t, result)
				require.Equal(t, 10, result.Usage.InputTokens)
				require.Equal(t, 5, result.Usage.OutputTokens)
				require.Equal(t, 1, stub.calls)
				require.Equal(t, "vertex-test-key", stub.lastReq.Header.Get("x-goog-api-key"))
				require.Empty(t, stub.lastReq.Header.Get("Authorization"))
				expected := "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-2.5-flash:generateContent"
				if project != "" {
					expected = "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-2.5-flash:generateContent"
				}
				require.Equal(t, expected, stub.lastReq.URL.String())
				require.Contains(t, w.Body.String(), "hello")
				require.NotContains(t, w.Body.String(), "vertex-test-key")
			})
		}
	}
}
