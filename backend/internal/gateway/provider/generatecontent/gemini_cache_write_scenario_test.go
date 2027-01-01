package generatecontent_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/capture"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/generatecontent"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// gemini_cache_write_scenario_test.go covers gemini_attempts.go and
// gemini_converted.go together with the completion projection.

// TestGeminiForwardDescribesChargedRequest forwards every client protocol, with
// and without streaming. Completion learns which Google API received the request
// and when, sees the counts exactly as the upstream reported them, and learns
// nothing chargeable about a relay.
func TestGeminiForwardDescribesChargedRequest(t *testing.T) {
	sent := pricing.GeminiCacheWriteStart
	const answer = `{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":30000,"cachedContentTokenCount":10000,"candidatesTokenCount":5,"totalTokenCount":30005}}`
	for _, relay := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			for _, source := range []protocol.ProtocolID{protocol.ProtocolGeminiGenerateContent, protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAIResponses} {
				t.Run(fmt.Sprintf("%s/stream=%t/relay=%t", source, stream, relay), func(t *testing.T) {
					header, payload := "application/json", answer
					if stream {
						header, payload = "text/event-stream", "data: "+answer+"\n\n"
					}
					stub := &geminiCompatHTTPUpstreamStub{response: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {header}}, Body: io.NopCloser(strings.NewReader(payload))}}
					svc := newGeminiFixture(geminiDependencies{cfg: &generatecontent.Options{}, httpUpstream: stub})
					svc.Now = func() time.Time { return sent }
					record := &providercore.Record{
						ID: 812, Platform: capability.PlatformGemini, Type: capability.ProviderTypeAPIKey,
						Credentials: map[string]any{"api_key": "key", "model_mapping": map[string]any{"alias": "gemini-4-neon"}},
					}
					want := google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: sent}
					if relay {
						record.Credentials["base_url"] = "https://relay.example.com"
						want.Surface = ""
					}
					value := gatewayprovider.NewExecutionProvider(record)
					c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/messages", nil)
					boundary := gatewayexchange.NewGoogleBoundary(c, svc.Options, false)
					var result *gatewayexecution.NativeResult
					var err error
					switch source {
					case protocol.ProtocolGeminiGenerateContent:
						action := "generateContent"
						if stream {
							action = "streamGenerateContent"
						}
						result, err = svc.ForwardNative(t.Context(), boundary, value, "alias", action, stream, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
					case protocol.ProtocolOpenAIResponses:
						result, err = svc.ForwardConverted(t.Context(), boundary, value, source, fmt.Appendf(nil, `{"model":"alias","stream":%t,"input":"hello"}`, stream))
					default:
						result, err = svc.ForwardConverted(t.Context(), boundary, value, source, fmt.Appendf(nil, `{"model":"alias","stream":%t,"max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`, stream))
					}
					require.NoError(t, err)
					billed := capture.ProjectMessagesCompletionResult(result, record)
					require.Equal(t, want, billed.GoogleRequest)
					require.Equal(t, 20000, billed.Usage.InputTokens)
					require.Equal(t, 10000, billed.Usage.CacheReadInputTokens)
					require.Zero(t, billed.Usage.CacheCreationInputTokens)
					require.False(t, billed.Usage.CacheWriteEstimated)
				})
			}
		}
	}
}
