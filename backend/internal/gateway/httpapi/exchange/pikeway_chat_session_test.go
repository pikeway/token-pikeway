package exchange

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_chat_session_test.go verifies tenant isolation and original-body session preservation.

func TestPikewayChatSessionSentByTransport(t *testing.T) {
	upstream := &openCodeSessionHTTPUpstream{}
	svc := openCodeSessionTestService()
	svc.Requests.Transport = upstream
	target := openCodeSessionTestProvider("https://relay.example/v1")
	target.Record.Extra = map[string]any{"openai_chat_session_id": true}
	c := newOpenCodeSessionTestContext(t, "conversation-789")
	c.Set("api_key", &apikey.APIKey{ID: 11})
	resp, err := svc.Requests.SendChat(t.Context(), c, target, "https://relay.example/v1/chat/completions", []byte(`{"model":"gpt-5"}`), false, "token", "", "")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.NotEmpty(t, upstream.request.Header.Get("X-Session-ID"))
	require.NotEqual(t, "conversation-789", upstream.request.Header.Get("X-Session-ID"))
	require.Empty(t, upstream.request.Header.Get("originator"))
}

func TestPikewayChatSession(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set("api_key", &apikey.APIKey{ID: 11})
	target := &gatewayprovider.ExecutionProvider{Record: provider.Record{ID: 7, Platform: "openai", Type: "apikey", Extra: map[string]any{"openai_chat_session_id": true}}}
	pikewayRememberChatSession(c, target, []byte(`{"metadata":{"user_id":"declared-session"}}`))
	headers := http.Header{}
	pikewayApplyChatSession(c, target, []byte(`{"messages":[]}`), headers)
	first := headers.Get("X-Session-ID")
	require.NotEmpty(t, first)
	require.NotEqual(t, "declared-session", first)
	c.Set("api_key", &apikey.APIKey{ID: 12})
	pikewayApplyChatSession(c, target, nil, headers)
	require.NotEqual(t, first, headers.Get("X-Session-ID"))
	c.Set("api_key", &apikey.APIKey{ID: 11})
	c.Request.Header.Set("Session-Id", "header-session")
	pikewayApplyChatSession(c, target, nil, headers)
	require.NotEqual(t, first, headers.Get("X-Session-ID"))
	stable := headers.Get("X-Session-ID")
	pikewayApplyChatSession(c, target, nil, headers)
	require.Equal(t, stable, headers.Get("X-Session-ID"))
	for _, kind := range []string{"oauth", "apikey"} {
		target.Record.Type = kind
		target.Record.Extra["openai_chat_session_id"] = kind != "apikey"
		headers = http.Header{}
		pikewayApplyChatSession(c, target, nil, headers)
		require.Empty(t, headers)
	}
}
