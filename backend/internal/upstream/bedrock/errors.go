package bedrock

import (
	"net/http"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// IsContentFilterError reports whether a Bedrock server error says that its
// content filter blocked the request or output. The outcome depends on the
// request, so other providers and retries give the same result.
func IsContentFilterError(status int, body []byte) bool {
	switch status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return strings.Contains(strings.ToLower(upstream.ExtractErrorMessage(body)), "blocked by content filtering policy")
	default:
		return false
	}
}
