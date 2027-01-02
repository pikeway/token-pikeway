package httpapi

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/errorpolicy"
	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// traffic_hook.go places extension hooks on HTTP model entries. The route
// middleware only prepares a response writer. An entry calls HookRequest once
// it knows the effective group, before it validates, reviews, or routes the
// body, so changed content passes every check that client content passes.
//
// The writer sits next to the client, below every wrapper that records
// ownership, usage, captures, or heartbeats. Those wrappers see what the
// gateway produced; only the client sees what an extension made of it.

const (
	trafficHookWriterKey   = "gateway_traffic_hook_writer"
	trafficHookRegistryKey = "gateway_traffic_hook_registry"
	trafficHookTurnsKey    = "gateway_traffic_hook_turns"

	// Error codes let a client tell an extension's decision from its failure.
	hookRejectedCode    = "request_rejected_by_extension"
	hookUnavailableCode = "gateway_extension_unavailable"
)

// HookedRequest describes the client request passed to request hooks.
type HookedRequest struct {
	Protocol  protocol.ProtocolID // client wire protocol
	Operation string              // traffichook operation name
	Model     string              // model from the URL; empty reads it from the body
	Stream    bool                // streaming chosen by the URL; otherwise read from the body
	Key       *apikey.APIKey      // effective key after client group fallback
	UserID    int64               // authenticated caller
	Body      []byte              // decoded request body
}

// hookFailure is the client view of a refusal or a failed required extension.
type hookFailure struct {
	status              int    // intended HTTP status
	kind, code, message string // protocol-neutral error fields
}

// TrafficHooks prepares every request for extension hooks. Without an active
// extension it adds no writer, so replies keep their direct path.
// @project-doc docs/architecture/gateway_request_lifecycle.md#traffic_hooks
func TrafficHooks(registry traffichook.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		if registry == nil {
			c.Next()
			return
		}
		if IsResponsesWSUpgrade(c.Request) {
			// A connection outlives policy changes; its frames look up the registry for each turn.
			c.Set(trafficHookRegistryKey, registry)
			c.Next()
			return
		}
		if !registry.Active() {
			c.Next()
			return
		}
		original := c.Writer
		w := &hookWriter{ResponseWriter: original, c: c, registry: registry}
		c.Writer = w
		c.Set(trafficHookWriterKey, w)
		completed := false
		defer func() {
			w.finish(completed)
			if c.Writer == w {
				c.Writer = original
			}
		}()
		c.Next()
		completed = true
	}
}

// HookRequest passes a request through the extensions of its group and returns
// the body to process. It writes the client error and returns false when an
// extension refuses the request or a required extension fails. A body that is
// not a JSON object stays unchanged for the entry's own rejection.
func HookRequest(c *gin.Context, in HookedRequest) ([]byte, bool) {
	if in.Body = pikewayLoopRequest(c, in); in.Body == nil { // Pikeway: a repeated tool call was answered here.
		return nil, false
	}
	value, _ := c.Get(trafficHookWriterKey)
	w, _ := value.(*hookWriter)
	if w == nil || in.Key == nil || in.Key.GroupID == nil || !isJSONObject(in.Body) {
		return in.Body, true
	}
	call := traffichook.Call{
		Protocol: in.Protocol, Operation: in.Operation, Model: in.Model, Stream: in.Stream,
		GroupID: *in.Key.GroupID, UserID: in.UserID,
	}
	if call.Model == "" {
		call.Model = gjson.GetBytes(in.Body, "model").String()
		call.Stream = gjson.GetBytes(in.Body, "stream").Bool()
	}
	chain := w.registry.Open(call)
	if chain == nil {
		return in.Body, true
	}
	ctx := c.Request.Context()
	body := in.Body
	if chain.HandlesRequests() {
		changed, err := chain.Request(ctx, bytes.Clone(body), traffichook.CheckRequest)
		if err != nil {
			writeHookFailure(c, in.Protocol, err)
			return nil, false
		}
		body = changed
	}
	if in.Operation == traffichook.OperationGenerate {
		w.arm(ctx, call, chain)
	}
	return body, true
}

// writeHookFailure answers a request that no extension let through.
func writeHookFailure(c *gin.Context, source protocol.ProtocolID, err error) {
	failure := hookFailureOf(err)
	if failure.status != http.StatusServiceUnavailable {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
	}
	switch source {
	case protocol.ProtocolAnthropicMessages:
		WriteAnthropicError(c, failure.status, failure.kind, failure.code, failure.message)
	case protocol.ProtocolGeminiGenerateContent:
		WriteGoogleError(c, failure.status, failure.message)
	default:
		DefaultOpenAIErrorOutput().WriteStreamingErrorWithCode(c, failure.status, failure.kind, failure.code, failure.message, false, false)
	}
}

// hookFailureOf selects the client error. The cause of a failed extension is
// already logged and stays out of the message.
func hookFailureOf(err error) hookFailure {
	if rejection, ok := errors.AsType[*traffichook.Rejection](err); ok {
		return hookFailure{status: rejection.Status, kind: errorpolicy.ClientType(rejection.Status), code: hookRejectedCode, message: rejection.Message}
	}
	return hookFailure{status: http.StatusServiceUnavailable, kind: "api_error", code: hookUnavailableCode, message: "A gateway extension required for this group is unavailable, please retry later"}
}

// clientGone reports an error caused by the client's own cancellation.
func clientGone(ctx context.Context) bool { return ctx.Err() != nil }

// isJSONObject reports whether the body is one valid JSON object.
func isJSONObject(body []byte) bool {
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '{' && gjson.ValidBytes(body)
}
