package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
)

// TestResolveClientSession logs the resolved session on the request's logger at
// debug level only, without any raw identifier. The session is resolved and kept
// at every level.
func TestResolveClientSession(t *testing.T) {
	observe := func(debug bool) []observer.LoggedEntry {
		level := zap.InfoLevel
		if debug {
			level = zap.DebugLevel
		}
		core, logs := observer.New(level)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", nil)
		c.Request.Header.Set("Session-Id", "secret-session")
		c.Request = c.Request.WithContext(logging.IntoContext(c.Request.Context(), zap.New(core).With(zap.String("request_id", "r1"))))
		c.Set("api_key", &apikey.APIKey{ID: 42})
		info := ResolveClientSession(c, []byte(`{"input":"hello"}`))
		require.Equal(t, "secret-session", info.ClientSessionID)
		require.Equal(t, info, ClientSession(c), "later consumers read the resolved session")
		return logs.All()
	}

	require.Empty(t, observe(false))
	entries := observe(true)
	require.Len(t, entries, 1)
	require.Equal(t, "gateway.session_resolved", entries[0].Message)
	fields := entries[0].ContextMap()
	for key, want := range map[string]any{
		"request_id": "r1", "caller_scope": "key:42", "session_source": "Session-Id",
		"session_explicit": true, "session_level": "compaction",
	} {
		require.Equal(t, want, fields[key], key)
	}
	require.NotContains(t, fields, "session")
	for key, value := range fields {
		require.NotEqual(t, "secret-session", value, key)
	}

	require.NotPanics(t, func() { ResolveClientSession(nil, nil) })
}
