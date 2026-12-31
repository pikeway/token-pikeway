package harness_regression

import (
	_ "embed"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	conversationhttp "github.com/TokenFlux/TokenRouter/internal/gateway/conversation/httpapi"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// harness_routing_scenario_test.go covers the affinity keys the ingresses derive
// in gateway/httpapi/{session_identity,session_resolution}.go and
// conversation/httpapi/gemini_native.go (capabilities 1 and 2).

// storedRoutingKeys holds the key every fixture had before the ingresses resolved
// a SessionInfo, computed with the code of commit 6b7111ee25. Provider bindings
// are stored under these keys, so a changed key moves running conversations to
// other providers and loses their prompt cache.
//
//go:embed testdata/stored_routing_keys.tsv
var storedRoutingKeys string

// routingRequest is one request as an ingress receives it.
type routingRequest struct {
	name    string // ingress, client and shape
	ingress string
	client  sessionClient
	c       *gin.Context
	body    []byte
}

// key returns the affinity key of the request the way its ingress derives it.
func (r routingRequest) key() string {
	switch r.ingress {
	case "messages":
		key, _ := gatewayhttp.RouteTextSession(r.c, protocol.ProtocolAnthropicMessages, "m", r.body)
		return key
	case "chat":
		key, _ := gatewayhttp.RouteTextSession(r.c, protocol.ProtocolOpenAIChatCompletions, "m", r.body)
		return key
	case "responses":
		key, _ := gatewayhttp.RouteTextSession(r.c, protocol.ProtocolOpenAIResponses, "m", r.body)
		return key
	case "websocket":
		return gatewayhttp.RouteConnectionSession(r.c, r.body, "connection")
	default:
		key, _ := conversationhttp.RouteGeminiSession(r.c, 7, r.body, r.body, r.body)
		return key
	}
}

// routingRequests sends every client, and the signals that identify a request
// without naming a client, through every ingress.
func routingRequests(t *testing.T) []routingRequest {
	t.Helper()
	clients := slices.Clone(sessionClients)
	clients = append(clients,
		sessionClient{clientType: "cache-key", signal: signal{body: members{"prompt_cache_key": "app"}}},
		sessionClient{clientType: "response-chain", signal: signal{body: members{"previous_response_id": "resp_1"}}},
		sessionClient{clientType: "grok", signal: signal{headers: map[string]string{"X-Grok-Conv-Id": "grok-1"}}},
		sessionClient{clientType: "gemini-directory", signal: signal{body: members{"note": "/home/u/.gemini/tmp/" + strings.Repeat("ab", 32)}}},
	)
	var requests []routingRequest
	for _, ingress := range []struct {
		name     string
		protocol protocol.ProtocolID
	}{
		{"messages", messagesProtocol},
		{"chat", chatProtocol},
		{"responses", responsesProtocol},
		{"websocket", responsesProtocol},
		{"gemini", geminiProtocol},
	} {
		for _, client := range clients {
			client.protocol = ingress.protocol
			for _, shape := range []struct {
				name  string
				parts []signal
			}{
				{"first turn", []signal{client.history("Fix the parser"), client.signal}},
				{"later turn", []signal{client.history("Fix the parser", "Done", "Now the tests"), client.signal}},
				{"system prompt", []signal{{body: members{"system": "You are an agent.", "instructions": "You are an agent."}}, client.history("Fix the parser"), client.signal}},
				{"fork", []signal{client.history("Fix the parser"), client.signal, client.fork}},
				{"no messages", []signal{{body: members{"model": "m"}}, client.signal}},
			} {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
				c.Set("api_key", &apikey.APIKey{ID: 7})
				body := members{}
				for _, part := range shape.parts {
					for name, value := range part.headers {
						c.Request.Header.Set(name, value)
					}
					maps.Copy(body, part.body)
				}
				requests = append(requests, routingRequest{
					name:    fmt.Sprintf("%s/%s/%s", ingress.name, client.clientType, shape.name),
					ingress: ingress.name, client: client, c: c, body: mustJSON(t, body),
				})
			}
		}
	}
	return requests
}

// TestSessionInfo_RoutingKeepsStoredBindings compares the key of every request
// with the one it had before. A request that had none may only gain a key from
// its resolved session, which is not yet bound to any provider.
func TestSessionInfo_RoutingKeepsStoredBindings(t *testing.T) {
	stored := map[string]string{}
	for line := range strings.Lines(storedRoutingKeys) {
		name, key, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		require.True(t, ok, line)
		stored[name] = key
	}
	requests := routingRequests(t)
	require.Len(t, stored, len(requests), "every fixture has a stored key")
	for _, request := range requests {
		t.Run(request.name, func(t *testing.T) {
			want, known := stored[request.name]
			require.True(t, known)
			key := request.key()
			info := gatewayhttp.ClientSession(request.c)
			routed, _ := info.ForPurpose(session.Routing)
			require.Equal(t, key, routed, "consumers read the same key")
			if want != "" {
				require.Equal(t, want, key)
				return
			}
			require.Equal(t, info.IsExplicit, key != "", "only a declared session adds a key")
		})
	}
}
