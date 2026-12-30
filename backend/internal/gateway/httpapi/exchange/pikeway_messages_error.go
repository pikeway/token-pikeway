package exchange

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// pikeway_messages_error.go preserves recognized structured upstream error codes
// on uncommitted Messages HTTP 400 replies without overriding administrator rules.

func pikewayMessagesErrorCode(body []byte) string {
	if !gjson.ValidBytes(body) {
		return ""
	}
	field := gjson.GetBytes(body, "error.code")
	if field.Type != gjson.String {
		return ""
	}
	code := strings.TrimSpace(field.String())
	switch code {
	case "upstream_error", "invalid_function_parameters", "unsupported_parameter", "unknown_parameter", "invalid_value", "invalid_parameter", "missing_required_parameter", "context_length_exceeded":
		return code
	}
	return ""
}

func pikewayWriteMessagesCode(c *gin.Context, platform string, upstreamStatus, clientStatus int, body []byte, kind, message string) bool {
	if c == nil || c.Request == nil || upstreamStatus != http.StatusBadRequest || gatewayhttp.CommittedSSE(c) || gatewayhttp.MatchUpstreamRule(c, platform, upstreamStatus, body) != nil {
		return false
	}
	source, _ := requeststate.ClientProtocolFromContext(c.Request.Context())
	if source != protocol.ProtocolAnthropicMessages && !(source == "" && strings.HasSuffix(c.Request.URL.Path, "/v1/messages")) {
		return false
	}
	code := pikewayMessagesErrorCode(body)
	if code == "" {
		return false
	}
	gatewayhttp.WriteAnthropicError(c, clientStatus, kind, code, message)
	return true
}
