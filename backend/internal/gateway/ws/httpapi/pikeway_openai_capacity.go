package httpapi

import (
	"context"
	"net/http"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/health"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_openai_capacity.go observes explicit model overload rules in the HTTP
// bridge even when capacity recovery bypasses ordinary provider health policy.

func (s *OpenAIWebSocketExecutor) pikewayBridgeCapacityPolicy(ctx context.Context, value *gatewayprovider.ExecutionProvider, model string, headers http.Header, payload []byte, previous *openAIWSTerminalPolicyDecision) openAIWSTerminalPolicyDecision {
	failure := openai.ClassifyStreamFailure(payload, openai.ExtractOpenAISSEErrorMessage(payload))
	decision := providercore.UpstreamErrorDecision{Policy: providercore.ErrorPolicyNone}
	if previous != nil {
		decision = previous.Decision
	} else {
		decision = health.ApplyOpenAIResponseHealth(ctx, s.Output.Health, value, failure.Status, headers, payload, false, model)
	}
	return openAIWSTerminalPolicyDecision{StatusCode: failure.Status, Decision: decision}
}

// pikewayWSFailure preserves an already-applied health veto. The ordinary
// capacity builder otherwise re-enables same-provider recovery from the body.
func pikewayWSFailure(value *gatewayprovider.ExecutionProvider, status int, headers http.Header, body []byte, message string, retry, blocked bool) *failover.UpstreamFailoverError {
	failure := health.NewOpenAIUpstreamFailure(value, status, headers, body, message, retry)
	return pikewayWSFailureVeto(value, failure, blocked)
}

func pikewayWSFailureVeto(value *gatewayprovider.ExecutionProvider, failure *failover.UpstreamFailoverError, blocked bool) *failover.UpstreamFailoverError {
	if value == nil || value.Record.Platform != capability.PlatformOpenAI {
		return failure
	}
	if blocked || failure.StatusCode == http.StatusTooManyRequests && openai.IsUsageLimitReachedError(failure.ResponseBody) {
		failure.ProviderBlocked = true
		failure.RetryableOnSameProvider = false
	}
	return failure
}
