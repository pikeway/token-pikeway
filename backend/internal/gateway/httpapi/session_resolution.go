package httpapi

import (
	"context"
	"strconv"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	gatewaysession "github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// session_resolution.go resolves the session of a request once at its ingress
// and keeps the result for every later consumer. Usage records, provider
// affinity and stored state each ask SessionInfo.ForPurpose for the identifier
// they may use, so they cannot disagree about which conversation a request
// belongs to.

// clientSessionContextKey holds the SessionInfo of the request in Gin context.
const clientSessionContextKey = "gateway_client_session"

// ResolveClientSession resolves the session of body, remembers it for
// ClientSession and describes it in the debug log without raw identifiers.
func ResolveClientSession(c *gin.Context, body []byte) gatewaysession.SessionInfo {
	info := ExtractClientSession(c, body)
	if c == nil {
		return info
	}
	c.Set(clientSessionContextKey, info)
	if c.Request != nil {
		logClientSession(c, info)
	}
	return info
}

// ClientSession returns the session resolved at the ingress. Endpoints that
// have no conversation body, such as media generation, resolve none, so their
// session comes from the request headers.
func ClientSession(c *gin.Context) gatewaysession.SessionInfo {
	if c != nil {
		if value, ok := c.Get(clientSessionContextKey); ok {
			if info, ok := value.(gatewaysession.SessionInfo); ok {
				return info
			}
		}
	}
	return ExtractClientSession(c, nil)
}

// ExtractClientSession resolves the session of body without remembering it.
func ExtractClientSession(c *gin.Context, body []byte) gatewaysession.SessionInfo {
	if c == nil || c.Request == nil {
		return gatewaysession.SessionInfo{}
	}
	meta := map[string]string{gatewaysession.MetaAPIKeyID: strconv.FormatInt(APIKeyIDFromContext(c), 10)}
	if c.Request.URL != nil {
		meta[gatewaysession.MetaRequestPath] = c.Request.URL.Path
	}
	return gatewaysession.ExtractSessionInfo(c.Request.Header, body, meta)
}

// RouteClientSession records the affinity key an ingress derived and returns the
// key routing uses. Stored bindings are found under existing keys, so a nonempty
// key wins unless the client belongs to those that route by the session they
// declare. A request the ingress could not identify is keyed by its resolved
// session. derive turns either identifier into a key of the same form.
func RouteClientSession(c *gin.Context, key string, derive func(id string) string) string {
	info := ClientSession(c)
	info.RoutingKey = key
	if id, ok := info.DeclaredRouting(); ok {
		// A key that already names the declared session keeps its binding.
		if key == "" || key != derive(info.ClientSessionID) {
			info.RoutingKey = derive(id)
		}
	} else if key == "" {
		if id, ok := info.ForPurpose(gatewaysession.Routing); ok {
			info.RoutingKey = derive(id)
		}
	}
	if c != nil {
		c.Set(clientSessionContextKey, info)
	}
	return info.RoutingKey
}

// WithSessionFamily lets provider selection and feedback in ctx follow the
// session tree the client declared.
func WithSessionFamily(ctx context.Context, c *gin.Context) context.Context {
	own, ancestors := ClientSession(c).Family()
	return requeststate.WithSessionFamily(ctx, requeststate.SessionFamily{Own: sessionFamilyKeys(own), Ancestors: sessionFamilyKeys(ancestors)})
}

// sessionFamilyKeys hashes hints into cache keys that cannot equal the key of an
// ordinary session.
func sessionFamilyKeys(hints []string) []string {
	keys := make([]string, 0, len(hints))
	for _, hint := range hints {
		keys = append(keys, "family:"+scheduler.DeriveSessionHash(hint))
	}
	return keys
}

// UsageSessionID returns the identifier usage records of this request store, or
// empty when the client declared none.
func UsageSessionID(c *gin.Context) string {
	id, _ := ClientSession(c).ForPurpose(gatewaysession.UsageLog)
	return id
}

// SessionResolution explains the session of this request to administrators: the
// field that named it and, when selection is known, why it chose the provider.
func SessionResolution(c *gin.Context, selection *gatewayprovider.SelectionResult) *telemetry.SessionResolution {
	info := ClientSession(c)
	resolution := &telemetry.SessionResolution{Source: info.Source, Declared: info.IsExplicit}
	if selection != nil {
		resolution.Selection = selection.SessionReason
	}
	return telemetry.NormalizeSessionResolution(resolution)
}

func logClientSession(c *gin.Context, info gatewaysession.SessionInfo) {
	entry := logging.FromContext(c.Request.Context()).Check(zap.DebugLevel, "gateway.session_resolved")
	if entry == nil {
		return
	}
	attrs := gatewaysession.LogFields(info)
	fields := make([]zap.Field, 0, len(attrs))
	for _, attr := range attrs {
		fields = append(fields, zap.Any(attr.Key, attr.Value.Any()))
	}
	entry.Write(fields...)
}
