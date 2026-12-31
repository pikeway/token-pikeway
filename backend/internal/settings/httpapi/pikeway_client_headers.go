package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// pikeway_client_headers.go rejects raw header controls before HTTP settings normalization.
// This validation precedes opening the update session, so rejected input cannot
// read, persist or publish settings even when a later layer trims whitespace.

func pikewayRejectClientHeaderControls(c *gin.Context, userAgent *string) bool {
	if userAgent == nil {
		return false
	}
	for i := range len(*userAgent) {
		b := (*userAgent)[i]
		if (b < ' ' && b != '\t') || b == 0x7f {
			httpx.Error(c, http.StatusBadRequest, "openai_codex_user_agent must not contain control characters")
			return true
		}
	}
	return false
}
