package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// pikeway_antigravity_gate.go is a Pikeway addition: it refuses, or only logs,
// requests of other clients in groups reserved for the official Antigravity client.

const antigravityGateMessage = "This group only allows the official Antigravity client (Enterprise Gateway mode)"

// PikewayAntigravityGate runs before next, the group assignment guard every
// gateway chain has right after API key authentication. mode returns "log",
// "block" or anything else for a group without a gate.
func PikewayAntigravityGate(mode func(ctx context.Context, groupID int64) string, next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !antigravityGateAllows(c, mode) {
			c.Abort()
			return
		}
		next(c)
	}
}

func antigravityGateAllows(c *gin.Context, mode func(context.Context, int64) string) bool {
	// A composite key has its group selected from the model by now.
	key, ok := EffectiveAPIKey(c)
	if !ok || key == nil || key.GroupID == nil {
		return true
	}
	m := mode(c.Request.Context(), *key.GroupID)
	if m != "log" && m != "block" {
		return true
	}
	reason, done := antigravityGateReason(c)
	if !done {
		return false // reading the body failed and the error is written
	}
	if reason == "" {
		return true
	}
	ua := c.Request.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	slog.Warn("antigravity_client_gate", "mode", m, "reason", reason, "group_id", *key.GroupID,
		"api_key_id", key.ID, "user_id", key.UserID, "method", c.Request.Method, "path", c.Request.URL.Path, "user_agent", ua)
	if m != "block" {
		return true
	}
	MarkOpsClientBusinessLimited(c, RouteLimitLocalPolicyDenied)
	writeAntigravityGateError(c)
	return false
}

// writeAntigravityGateError answers in the format of the endpoint.
func writeAntigravityGateError(c *gin.Context) {
	path := c.Request.URL.Path
	switch {
	case strings.Contains(path, "/v1beta/"):
		GoogleErrorWriter(c, http.StatusForbidden, antigravityGateMessage)
	case strings.Contains(path, "/messages"):
		AnthropicErrorWriter(c, http.StatusForbidden, antigravityGateMessage)
	default:
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{
			"type": "permission_error", "code": "client_not_allowed", "message": antigravityGateMessage,
		}})
	}
}

// antigravityGateReason returns why the request is refused, "" when it is fine.
func antigravityGateReason(c *gin.Context) (reason string, done bool) {
	route := c.FullPath()
	if c.Request.Method == http.MethodGet {
		// Listings spend nothing. Other GETs do: WebSocket inference is one.
		if strings.HasSuffix(route, "/models") || strings.HasSuffix(route, "/models/*model") || strings.HasSuffix(route, "/usage") {
			return "", true
		}
		return "endpoint", true
	}
	if c.Request.Method != http.MethodPost || !strings.HasSuffix(route, "/v1beta/models/*modelAction") {
		return "endpoint", true
	}
	if strings.HasSuffix(c.Param("modelAction"), ":countTokens") {
		if !clientmeta.AntigravityUserAgentOK(c.Request.UserAgent()) {
			return "user_agent", true
		}
		return "", true
	}
	body, err := ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if limit, ok := RequestBodyLimitError(err); ok {
			GoogleErrorWriter(c, http.StatusRequestEntityTooLarge, BodyTooLargeMessage(limit.Limit))
		} else {
			status, message := RequestBodyReadFailure(c.Request, err)
			GoogleErrorWriter(c, status, message)
		}
		c.Abort()
		return "", false
	}
	SetRequestBody(c.Request, body)
	return clientmeta.AntigravityClientMismatch(c.Request.UserAgent(), body), true
}
