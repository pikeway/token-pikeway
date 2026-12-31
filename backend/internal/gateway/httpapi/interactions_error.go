package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
)

// interactions_error.go writes local failures of the Gemini Interactions entry.
// Its envelope is {"error":{"code","message"}} with a string code, which differs
// from both the Google RPC shape of the other /v1beta routes and the OpenAI
// shape. The shared writers of both families detect the route and end here, so
// no caller between admission and settlement needs its own case.

// InboundIsInteractions reports whether the client called the Interactions entry
// or one of its resources.
func InboundIsInteractions(c *gin.Context) bool {
	return c != nil && c.Request != nil && c.Request.URL != nil && gemini.IsInteractionsEndpoint(c.Request.URL.Path)
}

// GeminiInteractionsResource answers for operations on a stored interaction. The
// gateway never lets the provider store one, so there is nothing to read, delete
// or cancel, and the request must not reach a provider.
func GeminiInteractionsResource(c *gin.Context) {
	WriteGoogleError(c, http.StatusNotFound, "This gateway does not store interactions, so they cannot be read, deleted or cancelled")
}

// writeInteractionsError delivers the final error once: as JSON, or as an error
// event when the stream is already open.
func writeInteractionsError(c *gin.Context, status int, message string) {
	if !BeginGoogleError(c) {
		return
	}
	if strings.TrimSpace(message) == "" {
		message = http.StatusText(status)
	}
	code := gemini.InteractionsErrorCode(status)
	if !CommittedSSE(c) {
		c.Data(status, "application/json; charset=utf-8", gemini.EncodeInteractionsError(code, message))
		return
	}
	MarkOpsStreamFailure(c, "upstream_error", code, message, status)
	EmitLocalTerminalSSE(c, fmt.Appendf(nil, "event: error\ndata: %s\n\n", gemini.EncodeInteractionsErrorEvent(code, message)))
}
