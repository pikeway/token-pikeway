package sdk

import (
	"context"
	"net/http"
)

// hooks.go declares the model-traffic contributions of a plugin. A plugin
// implements any subset of the three interfaces and lists the same names in
// backend.hooks of its manifest. The host calls them only for groups that an
// administrator selected after granting the matching permission.
//
// Hooks receive the JSON exchanged with the client in the client's own
// protocol. They never receive headers, keys, account names, or anything about
// the upstream account. The host rechecks every replacement: model, stream,
// event type, and reported usage always keep their original values, and a
// replacement that breaks those rules counts as a plugin failure.

// RequestHook inspects each client request before the host validates and routes it.
type RequestHook interface {
	// HookRequest returns a verdict for one request body. The body belongs to the
	// callback and may be modified. Returning an error, panicking, or exceeding
	// the deadline applies the administrator's failure policy.
	HookRequest(ctx context.Context, call HookCall, body []byte) (HookVerdict, error)
}

// ResponseHook inspects each complete successful JSON response.
type ResponseHook interface {
	// HookResponse returns a verdict for one response body before client delivery.
	// Upstream work and its cost already exist, so a rejection hides the answer
	// but does not refund it.
	HookResponse(ctx context.Context, call HookCall, body []byte) (HookVerdict, error)
}

// StreamHook inspects successful streams event by event.
type StreamHook interface {
	// HookStream creates the filter of one stream. It must return quickly and
	// must not block; a nil filter keeps every event of that stream.
	HookStream(call HookCall) StreamFilter
}

// StreamFilter holds the plugin's state of one stream.
type StreamFilter interface {
	// HookEvent returns a verdict for the next event. Calls of one filter never
	// overlap. Sent events cannot be recalled: a rejection ends the stream with an
	// error event. After a plugin restart a new filter starts at a later index.
	HookEvent(ctx context.Context, event StreamEvent) (HookVerdict, error)
}

// HookCall identifies one client request with the minimum fields a hook needs.
type HookCall struct {
	ID        string // random identity shared by all hooks of the request
	Protocol  string // client wire protocol name
	Operation string // generate or count_tokens
	Model     string // model name sent by the client
	Stream    bool   // client-requested streaming
	GroupID   int64  // serving group identifier
	Caller    string // opaque caller handle, stable within this plugin
}

// StreamEvent carries one JSON event of a stream.
type StreamEvent struct {
	Name  string // protocol event name, empty when the protocol has none
	Body  []byte // event JSON object owned by the callback
	Index int64  // zero-based position among the events delivered to this plugin
}

// HookVerdict tells the host how to continue. Its zero value keeps the original.
type HookVerdict struct {
	body   []byte         // replacement JSON object
	drop   bool           // omitted stream event
	reject *hookRejection // refusal shown to the client
}

// hookRejection explains a refused request to the client.
type hookRejection struct {
	status  int    // HTTP client error status
	message string // client-visible explanation
}

// KeepOriginal leaves the inspected content unchanged.
func KeepOriginal() HookVerdict { return HookVerdict{} }

// ReplaceWith delivers a changed JSON object. An empty body keeps the original.
func ReplaceWith(body []byte) HookVerdict { return HookVerdict{body: body} }

// DropEvent omits one stream event. The host refuses it for requests, complete
// responses, and events that end a stream.
func DropEvent() HookVerdict { return HookVerdict{drop: true} }

// RejectCall refuses the client request with a status between 400 and 499.
// Other statuses become 403. The host shows at most 500 characters of the
// message, so it must not contain private data.
func RejectCall(status int, message string) HookVerdict {
	if status < http.StatusBadRequest || status >= http.StatusInternalServerError {
		status = http.StatusForbidden
	}
	return HookVerdict{reject: &hookRejection{status: status, message: message}}
}
