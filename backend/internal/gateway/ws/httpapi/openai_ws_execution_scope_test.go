package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// executionScopeContext returns a handshake with the given header pairs.
func executionScopeContext(headers ...string) *gin.Context {
	groupID := int64(7)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	for i := 0; i < len(headers); i += 2 {
		c.Request.Header.Set(headers[i], headers[i+1])
	}
	c.Set("api_key", &apikey.APIKey{ID: 11, GroupID: &groupID})
	return c
}

// TestResolveWSExecutionScope checks which requests count as one execution.
func TestResolveWSExecutionScope(t *testing.T) {
	const metadata = "X-Codex-Turn-Metadata"
	scope := func(body string, headers ...string) string {
		return resolveWSExecutionScope(executionScopeContext(headers...), []byte(body), 11).hash
	}
	parent := scope(`{}`, "session-id", "s", "thread-id", "a")
	require.NotEmpty(t, parent)
	require.NotEqual(t, parent, scope(`{}`, "session-id", "s", "thread-id", "b"))
	require.Equal(t, parent, scope(`{}`, "session-id", "s", "x-codex-window-id", "a:3"))
	thread := scope(`{}`, "thread-id", "a")
	require.NotEmpty(t, thread)
	require.Equal(t, thread, scope(`{"client_metadata":{"thread_id":"a"}}`))
	require.NotEqual(t, thread, resolveWSExecutionScope(executionScopeContext("thread-id", "a"), nil, 12).hash)

	for _, kind := range []string{"turn", "prewarm", "compaction"} {
		require.Equal(t, thread, scope(`{}`, metadata, `{"thread_id":"a","request_kind":"`+kind+`"}`), kind)
	}
	require.NotEqual(t, thread, scope(`{}`, metadata, `{"thread_id":"a","request_kind":"memory"}`))
	require.NotEqual(t, scope(`{}`, "session-id", "s"), scope(`{}`, "session-id", "s", "X-Openai-Subagent", "review"))

	require.Empty(t, scope(`{"input":"hello"}`), "request content is no execution identity")
	require.Empty(t, scope(`{"prompt_cache_key":"app"}`), "conversations can share a cache key")
}

// TestExecutionPreemption opens connections of one Codex session. Sub-agents
// run side by side; only a new connection of the same thread replaces another.
func TestExecutionPreemption(t *testing.T) {
	svc := newWSFixture(wsFixtureInputs{})
	target := &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, ID: 1, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}}
	begin := func(headers ...string) (context.Context, bool) {
		ctx, cleanup, armed := svc.BeginOpenAIWSIngressSessionPreemption(context.Background(), executionScopeContext(headers...), target, []byte(`{"type":"response.create","input":"hello"}`), nil)
		t.Cleanup(cleanup)
		return ctx, armed
	}
	parent, armed := begin("session-id", "s", "thread-id", "a")
	require.True(t, armed)
	child, armed := begin("session-id", "s", "thread-id", "b")
	require.True(t, armed)
	require.NoError(t, parent.Err())
	_, armed = begin("session-id", "s", "thread-id", "a")
	require.True(t, armed)
	require.ErrorIs(t, parent.Err(), context.Canceled)
	require.NoError(t, child.Err())

	_, armed = begin()
	require.False(t, armed)
}

// TestExecutionScopeAfterHintRemoval keeps the scope of a connection whose
// forwarded frames no longer carry the conversation that its first frame named.
func TestExecutionScopeAfterHintRemoval(t *testing.T) {
	c := executionScopeContext()
	opening := []byte(`{"conversation_id":"conv_1"}`)
	declared := resolveWSExecutionScope(c, opening, 11).hash
	require.NotEmpty(t, declared)
	require.Empty(t, resolveWSExecutionScope(c, []byte(`{}`), 11).hash)

	gatewayhttp.ResolveClientSession(c, opening)
	require.Equal(t, declared, resolveWSExecutionScope(c, []byte(`{}`), 11).hash)
	require.NotEqual(t, declared, resolveWSExecutionScope(c, []byte(`{"client_metadata":{"thread_id":"a"}}`), 11).hash)
}
