package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	sessiontestkit "github.com/TokenFlux/TokenRouter/internal/gateway/session/testkit"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// TestWSPrivateEventsReachOnlyCodex runs a bridged WebSocket turn whose upstream
// stream holds events of the Codex backend. Only Codex clients receive them.
func TestWSPrivateEventsReachOnlyCodex(t *testing.T) {
	private := []string{"codex.rate_limits", "response.metadata", "responsesapi.websocket_timing"}
	var sse strings.Builder
	for _, event := range private {
		_, _ = sse.WriteString(`data: {"type":"` + event + `"}` + "\n\n")
	}
	_, _ = sse.WriteString(`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5.1","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n")

	for userAgent, want := range map[string][]string{
		"codex_cli_rs/0.180.0 (Ubuntu 24.4.0; x86_64) xterm": append(private[:3:3], "response.completed"),
		"OpenAI/Python 2.9.0":                                {"response.completed"},
	} {
		t.Run(userAgent, func(t *testing.T) {
			options := &wsFixtureOptions{}
			options.Request.URLPolicy.AllowInsecureHTTP = true
			options.WS.HTTPBridgeThresholdBytes = 1
			options.WS.ReadTimeoutSeconds = 3
			options.WS.WriteTimeoutSeconds = 3
			svc := newWSFixture(wsFixtureInputs{options: options, cache: &sessiontestkit.StickyCache{}, corrector: openai.NewCodexToolCorrector(), transport: &auxiliaryHTTPRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse.String())),
			}}})
			provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{
				LoadLocation: time.LoadLocation, ID: 9003, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth,
				Credentials: map[string]any{"access_token": "test-token"}, Extra: map[string]any{"responses_websockets_v2_enabled": true},
				Concurrency: 1, Status: billing.StatusActive, Schedulable: true,
			}}

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.CloseNow() }()
				_, first, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = r.Clone(r.Context())
				_ = svc.ProxyResponsesWebSocketFromClient(r.Context(), c, conn, provider, "test-token", first, nil)
			}))
			defer server.Close()

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &coderws.DialOptions{HTTPHeader: http.Header{"User-Agent": {userAgent}}})
			require.NoError(t, err)
			defer func() { _ = client.CloseNow() }()
			require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"hi"}`)))

			var got []string
			for len(got) == 0 || got[len(got)-1] != "response.completed" {
				_, event, readErr := client.Read(ctx)
				require.NoError(t, readErr)
				got = append(got, gjson.GetBytes(event, "type").String())
			}
			require.Equal(t, want, got)
		})
	}
}
