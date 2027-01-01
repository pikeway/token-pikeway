package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// TestProtocolLabAntigravityTransientNotFound covers antigravity/not_found.go,
// generatecontent/antigravity_attempt.go and antigravity_converted.go. The
// generic Google 404 is retried on the same provider for every client protocol,
// while a 404 that names a cause reaches the client after one request.
func TestProtocolLabAntigravityTransientNotFound(t *testing.T) {
	const generic = `{"error":{"code":404,"message":"Requested entity was not found.","status":"NOT_FOUND"}}`
	clients := map[string]struct {
		spec labClientSpec
		body string
	}{
		"messages":  {labClientSpec{slug: "messages", protocol: protocol.ProtocolAnthropicMessages}, `{"model":"claude-sonnet-4-5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		"responses": {labClientSpec{slug: "responses", protocol: protocol.ProtocolOpenAIResponses}, `{"model":"gpt-5","stream":true,"input":"hi"}`},
		"chat":      {labClientSpec{slug: "chat", protocol: protocol.ProtocolOpenAIChatCompletions}, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		"gemini":    {labClientSpec{slug: "gemini", protocol: protocol.ProtocolGeminiGenerateContent, defaultModel: "gemini-2.5-pro"}, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	}
	cases := map[string]struct {
		failure  string
		failures int64 // leading failed requests
		inBand   bool  // failure arrives in a 200 stream
		requests int64
		status   int
	}{
		"recovers":         {failure: generic, failures: 2, requests: 3, status: http.StatusOK},
		"in_band":          {failure: `{"error":{"code":5,"message":"Requested entity was not found.","status":"NOT_FOUND"}}`, failures: 1, inBand: true, requests: 2, status: http.StatusOK},
		"persists":         {failure: generic, failures: 99, requests: 4, status: http.StatusBadGateway},
		"explicit_missing": {failure: `{"error":{"code":404,"message":"Resource projects/p was not found.","status":"NOT_FOUND"}}`, failures: 99, requests: 1, status: http.StatusNotFound},
	}
	prov := antigravityLabProviderSpecs()[1]
	success := compactionLabStream(prov, "recovered-answer", false)
	for clientName, client := range clients {
		for name, tc := range cases {
			t.Run(clientName+"/"+name, func(t *testing.T) {
				t.Parallel()
				var requests atomic.Int64
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					reply := success
					if requests.Add(1) <= tc.failures {
						if !tc.inBand {
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(http.StatusNotFound)
							_, _ = io.WriteString(w, tc.failure)
							return
						}
						reply = "data: " + tc.failure + "\n\n"
					}
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, reply)
				}))
				defer upstream.Close()
				lab := newProtocolLabRouter(t, labOptions{Providers: []labProvider{makeLabProviderSpec(101, 0, upstream.URL, prov)}})
				gateway := httptest.NewServer(lab)
				defer gateway.Close()

				status, _, body := sendLabClientRequest(t, gateway, client.spec, []byte(client.body))
				require.Equal(t, tc.status, status, string(body))
				require.Equal(t, tc.requests, requests.Load())
				require.Equal(t, tc.status == http.StatusOK, strings.Contains(string(body), "recovered-answer"), string(body))
				require.False(t, stage5ProviderWasPenalized(lab, 101))
			})
		}
	}
}
