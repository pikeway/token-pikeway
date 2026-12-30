package exchange

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_chat_session.go supplies isolated affinity IDs to opted-in API-key Chat relays.

const pikewayChatSessionKey = "pikeway.openai_chat_session"

func pikewayChatSessionEnabled(value *gatewayprovider.ExecutionProvider) bool {
	return value != nil && value.Record.Platform == "openai" && value.Record.Type == "apikey" && value.Record.GetExtraBool("openai_chat_session_id")
}

// pikewayRememberChatSession captures only the original declared identifier before conversion removes it.
func pikewayRememberChatSession(c *gin.Context, value *gatewayprovider.ExecutionProvider, body []byte) {
	if c == nil || !pikewayChatSessionEnabled(value) {
		return
	}
	if session := pikewayChatBodySession(body); session != "" {
		c.Set(pikewayChatSessionKey, session)
	}
}

// @project-doc docs/interfaces/openai_upstream.md#pikeway_chat_affinity
func pikewayApplyChatSession(c *gin.Context, value *gatewayprovider.ExecutionProvider, body []byte, headers http.Header) {
	if c == nil || c.Request == nil || headers == nil || !pikewayChatSessionEnabled(value) {
		return
	}
	keyID := gatewayhttp.APIKeyIDFromContext(c)
	if keyID <= 0 {
		return
	}
	var raw string
	for _, name := range []string{"session-id", "session_id", "conversation_id", "x-opencode-session", "x-codebuddy-session-id", "x-session-affinity", "x-session-id"} {
		if raw = strings.TrimSpace(c.GetHeader(name)); raw != "" {
			break
		}
	}
	if raw == "" {
		raw = c.GetString(pikewayChatSessionKey)
	}
	if raw == "" {
		raw = pikewayChatBodySession(body)
	}
	if isolated := openai.IsolateOpenAIUpstreamSessionID(keyID, "pikeway-chat-provider:"+strconv.FormatInt(value.Record.ID, 10), raw); isolated != "" {
		headers.Set("X-Session-ID", isolated)
	}
}

func pikewayChatBodySession(body []byte) string {
	for _, path := range []string{"prompt_cache_key", "metadata.user_id"} {
		if value := gjson.GetBytes(body, path); value.Type == gjson.String {
			if session := strings.TrimSpace(value.String()); session != "" {
				return session
			}
		}
	}
	return ""
}
