package responses

import (
	"net/http"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// request_filtered.go decides whether one native HTTP 400 response is a channel-filtered
// signal safe to hand to the outer provider-switch loop.

// RequestFilteredOptions binds one native HTTP Responses leg to opt-in filtered
// recovery policy. Host is the expected trusted HTTPS hostname for this leg.
type RequestFilteredOptions struct {
	Host      string
	Alternate bool
	// ImageIntent marks image generation or image-bridge intent on this attempt.
	ImageIntent bool
	// MaxErrorBodyBytes is the capture ceiling; payloads reaching it may be truncated.
	MaxErrorBodyBytes int64
	// ReplaySafe checks current outgoing body plus live downstream/commit/header state.
	ReplaySafe func(body []byte) bool
	// PassthroughRuleMatched reports whether an administrator rule claims this 400 body.
	PassthroughRuleMatched func(body []byte) bool
}

// active reports whether filtered interception applies to this leg.
func (o *RequestFilteredOptions) active() bool {
	return o != nil && o.Host != ""
}

// alternate reports whether this leg is the single alternate-host attempt.
func (o *RequestFilteredOptions) alternate() bool {
	return o != nil && o.Alternate
}

// signal returns the failover action and true only for a complete, grammar-matching
// filtered 400 body not claimed by an administrator passthrough rule. Replay-unsafe
// or partially read bodies still match so the fixed filtered terminal can be shown,
// but carry NextProviderStop so no provider switch occurs.
func (o *RequestFilteredOptions) signal(currentBody, payload []byte, readErr error) (failover.NextProviderAction, bool) {
	if !o.active() {
		return 0, false
	}
	if o.MaxErrorBodyBytes > 0 && int64(len(payload)) >= o.MaxErrorBodyBytes {
		return 0, false
	}
	if !openai.IsOpenAIRequestFiltered(payload) {
		return 0, false
	}
	if o.PassthroughRuleMatched != nil && o.PassthroughRuleMatched(payload) {
		return 0, false
	}
	if readErr != nil || o.ImageIntent || o.ReplaySafe == nil || !o.ReplaySafe(currentBody) {
		return failover.NextProviderStop, true
	}
	return failover.NextProviderRetry, true
}

// redirectFailure classifies an unfollowed HTTP 3xx response on a filtered leg.
func (o *RequestFilteredOptions) redirectFailure() *failover.UpstreamFailoverError {
	if o.alternate() {
		return failover.NewOpenAIRequestFilteredFailure(failover.NextProviderStop)
	}
	return &failover.UpstreamFailoverError{
		StatusCode:         http.StatusBadGateway,
		Stage:              failover.GatewayFailureStageInference,
		Scope:              failover.GatewayFailureScopeRequest,
		NextProviderAction: failover.NextProviderStop,
	}
}
