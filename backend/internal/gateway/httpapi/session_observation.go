package httpapi

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gatewaysession "github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
)

// session_observation.go logs which client signals identify a request's session.

// ObserveClientSession logs the resolved session of body under the request's
// logger. Resolution indexes the whole body, so it runs only when debug logs are
// enabled. The log never influences routing.
func ObserveClientSession(c *gin.Context, body []byte) {
	if c == nil || c.Request == nil {
		return
	}
	entry := logging.FromContext(c.Request.Context()).Check(zap.DebugLevel, "gateway.session_resolved")
	if entry == nil {
		return
	}
	info := gatewaysession.ExtractSessionInfo(c.Request.Header, body, map[string]string{
		gatewaysession.MetaAPIKeyID:    strconv.FormatInt(APIKeyIDFromContext(c), 10),
		gatewaysession.MetaRequestPath: c.Request.URL.Path,
	})
	attrs := gatewaysession.LogFields(info)
	fields := make([]zap.Field, 0, len(attrs))
	for _, attr := range attrs {
		fields = append(fields, zap.Any(attr.Key, attr.Value.Any()))
	}
	entry.Write(fields...)
}
