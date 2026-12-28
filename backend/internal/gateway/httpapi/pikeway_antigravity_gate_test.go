package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
)

func TestPikewayAntigravityGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const ua = "antigravity/cli/1.6.4 (aidev_client; auth_method=gateway)"
	const good = `{"labels":{"client":"antigravity-cli","cascade_id":"a2729894-484e-4e81-85b8-97d5b28d79e1","trajectory_id":"badc9f77-fd6d-412f-b466-0771f7acd0e8","request_id":"badc9f77-fd6d-412f-b466-0771f7acd0e8-0"},"systemInstruction":{"parts":[{"text":"Conversation ID: a2729894-484e-4e81-85b8-97d5b28d79e1"}]},"contents":[]}`

	do := func(mode, method, path, agent, body string) (int, string, string) {
		r := gin.New()
		group := int64(7)
		r.Use(func(c *gin.Context) { c.Set("gateway_effective_key", &apikey.APIKey{ID: 1, GroupID: &group}) })
		seen := "unreached"
		r.Use(PikewayAntigravityGate(func(_ context.Context, id int64) string {
			require.Equal(t, group, id)
			return mode
		}, func(c *gin.Context) { c.Next() }))
		h := func(c *gin.Context) { b, _ := io.ReadAll(c.Request.Body); seen = string(b); c.Status(http.StatusOK) }
		r.POST("/antigravity/v1beta/models/*modelAction", h)
		r.GET("/antigravity/v1beta/models", h)
		r.POST("/antigravity/v1/messages", h)
		r.GET("/antigravity/v1beta/models/*model", h)
		r.POST("/v1/chat/completions", h)
		r.GET("/v1/responses", h)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("User-Agent", agent)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String(), seen
	}
	const block, gen = "block", "/antigravity/v1beta/models/gemini-4-neon:streamGenerateContent"

	code, _, seen := do(block, "POST", gen, ua, good)
	require.Equal(t, 200, code)
	require.Equal(t, good, seen, "the handler still gets the body")

	code, msg, seen := do(block, "POST", gen, "curl/8", good)
	require.Equal(t, 403, code)
	require.Contains(t, msg, "PERMISSION_DENIED")
	require.Equal(t, "unreached", seen)

	for _, path := range []string{"/antigravity/v1/messages", "/v1/chat/completions"} {
		code, msg, _ = do(block, "POST", path, ua, good)
		require.Equal(t, 403, code, path)
		require.Contains(t, msg, "permission_error", path)
	}
	code, _, _ = do(block, "GET", "/v1/responses", ua, "")
	require.Equal(t, 403, code, "WebSocket inference")
	code, _, _ = do(block, "GET", "/antigravity/v1beta/models", "curl/8", "")
	require.Equal(t, 200, code, "listing")
	code, _, _ = do(block, "GET", "/antigravity/v1beta/models/m", "curl/8", "")
	require.Equal(t, 200, code, "one model")
	code, _, _ = do(block, "POST", "/antigravity/v1beta/models/m:countTokens", ua, "{}")
	require.Equal(t, 200, code)

	for _, setting := range []string{"log", "off"} {
		code, _, seen = do(setting, "POST", gen, "curl/8", "{}")
		require.Equal(t, 200, code, setting)
		require.Equal(t, "{}", seen)
	}
}
