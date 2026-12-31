package failover

import "context"

// request_filtered.go owns the request-local context opt-in and classified failure
// identity for one cross-host retry after channel-specific HTTP 400 request_filtered.

const (
	// OpenAIRequestFilteredReason labels a narrow channel-availability HTTP 400 rejection
	// that may switch once to another trusted host without penalizing provider health.
	OpenAIRequestFilteredReason GatewayFailureReason = "openai_request_filtered"
	// OpenAIRequestFilteredErrorCode and OpenAIRequestFilteredClientMessage are the
	// fixed public terminal error fields when filtered recovery ends.
	OpenAIRequestFilteredErrorCode     = "request_filtered"
	OpenAIRequestFilteredClientMessage = "Request filtered by the upstream gateway"
)

type requestFilteredContextKey struct{}

// OpenAIRequestFilteredContext carries startup trusted-host configuration and the
// current leg's identity to one native HTTP Responses attempt. Alternate marks the
// single alternate-host leg, where all provider-internal replays stay disabled.
type OpenAIRequestFilteredContext struct {
	Hosts      []string
	SourceHost string
	Alternate  bool
}

// WithOpenAIRequestFiltered binds filtered failover state to ctx for the native
// HTTP Responses execution path only. Other Forward callers omit it.
func WithOpenAIRequestFiltered(ctx context.Context, value OpenAIRequestFilteredContext) context.Context {
	return context.WithValue(ctx, requestFilteredContextKey{}, value)
}

// OpenAIRequestFilteredFromContext returns the request-scoped filtered settings and
// whether the caller opted this context into filtered recovery.
func OpenAIRequestFilteredFromContext(ctx context.Context) (OpenAIRequestFilteredContext, bool) {
	if ctx == nil {
		return OpenAIRequestFilteredContext{}, false
	}
	value, ok := ctx.Value(requestFilteredContextKey{}).(OpenAIRequestFilteredContext)
	return value, ok
}

// NewOpenAIRequestFilteredFailure builds a request-scoped HTTP 400 failure that never
// retries on the same provider and retains no upstream headers, IDs, or error bytes.
// next is NextProviderRetry when another host may be tried and NextProviderStop when
// output, replay safety, read completeness, or redirect rules forbid switching.
func NewOpenAIRequestFilteredFailure(next NextProviderAction) *UpstreamFailoverError {
	return &UpstreamFailoverError{
		StatusCode:              400,
		Stage:                   GatewayFailureStageInference,
		Scope:                   GatewayFailureScopeRequest,
		Reason:                  OpenAIRequestFilteredReason,
		RetryableOnSameProvider: false,
		NextProviderAction:      next,
	}
}
