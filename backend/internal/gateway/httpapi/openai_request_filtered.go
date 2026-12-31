package httpapi

import (
	"strings"

	"github.com/gin-gonic/gin"

	gatewayimage "github.com/TokenFlux/TokenRouter/internal/gateway/image"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// openai_request_filtered.go gates filtered Responses replay on unwritten downstream
// state, live context, absence of cyber marks, and client state headers.

// OpenAIRequestFilteredReplaySafe reports whether the HTTP response is completely
// unwritten and uncommitted, context is active and uncancelled, cyber policy has not
// marked the request, client session/turn headers are absent, and body satisfies the
// stateless text replay grammar.
func OpenAIRequestFilteredReplaySafe(c *gin.Context, body []byte, imageIntent bool) bool {
	if c == nil || c.Request == nil || c.Writer == nil {
		return false
	}
	if c.Writer.Written() || IsResponseCommitted(c) || GetOpsCyberPolicy(c) != nil || c.Request.Context().Err() != nil {
		return false
	}
	for key := range c.Request.Header {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "x-codex-") || lower == "conversation_id" || lower == "session_id" || lower == gatewayimage.ResponsesLiteHeaderKey {
			return false
		}
	}
	return openai.IsOpenAIRequestFilteredReplaySafe(body, imageIntent)
}
