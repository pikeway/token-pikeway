package httpapi

import (
	"errors"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// request_filtered.go enforces one opt-in cross-host switch for filtered native
// Responses HTTP 400s without touching ordinary provider recovery state.

const maxFilteredRetrySelections = 16

// FilteredFailoverRecovery implements conversation.FilteredFailoverRecovery. On
// the alternate leg it always stops further recovery. On the source leg it admits
// one switch only when the original request, group, trusted source host, and
// pre-exclusion pool all permit an alternate candidate.
// @project-doc docs/architecture/gateway_request_lifecycle.md#filtered_responses_failover
func (b *textSession) FilteredFailoverRecovery(failure *failover.AttemptFailure) (stop bool, switchOnce bool) {
	if b.filteredSource != "" {
		return true, false
	}
	if failure == nil {
		return false, false
	}
	original, ok := errors.AsType[*failover.UpstreamFailoverError](failure.Cause)
	if !ok || original == nil || original.Reason != failover.OpenAIRequestFilteredReason {
		return false, false
	}
	if failure.Policy == nil || !failure.Policy.RetryNext || !b.filteredRequestReplayEligible() {
		return true, false
	}
	sourceHost := gatewayprovider.OpenAIRequestFilteredHost(b.provider, b.filteredHosts)
	prepare := b.bindings.Selection.PrepareOpenAIRequestFilteredRetry
	if sourceHost == "" || prepare == nil || b.apiKey == nil || b.apiKey.GroupID == nil {
		return true, false
	}
	excluded := map[int64]struct{}{b.provider.Record.ID: {}}
	if !prepare(b.Context(), b.apiKey.GroupID, b.forwardModel, sourceHost, b.filteredHosts, excluded) {
		return true, false
	}
	b.filteredSource = sourceHost
	b.filteredExcluded = excluded
	return false, true
}

func (b *textSession) filteredRequestReplayEligible() bool {
	if b.c == nil || b.c.Request == nil || b.apiKey == nil || b.apiKey.GroupID == nil || *b.apiKey.GroupID <= 0 ||
		b.apiKey.Group == nil || b.apiKey.Group.ID != *b.apiKey.GroupID {
		return false
	}
	if b.source != protocol.ProtocolOpenAIResponses || !IsBareOpenAIResponsesPath(b.c) ||
		gatewayhttp.IsOpenAIResponsesCompactPath(b.c) || gatewayhttp.IsOpenAINativeCompactionV2(b.c) ||
		b.requireCompact || b.nativeCompactionV2 || b.responsesImageIntent || b.previousResponseID != "" {
		return false
	}
	if b.requestPlatform != "" && b.requestPlatform != capability.PlatformOpenAI {
		return false
	}
	body := b.sessionHashBody
	if len(body) == 0 {
		body = b.forwardBody
	}
	if len(body) == 0 {
		body = b.body
	}
	return gatewayhttp.OpenAIRequestFilteredReplaySafe(b.c, body, b.responsesImageIntent)
}

// mergedFilteredExcluded returns the scheduler exclusions merged with this
// request's pre-excluded non-alternate group members on the alternate leg.
func (b *textSession) mergedFilteredExcluded(excluded map[int64]struct{}) map[int64]struct{} {
	if b.filteredSource == "" || len(b.filteredExcluded) == 0 {
		return excluded
	}
	merged := make(map[int64]struct{}, len(excluded)+len(b.filteredExcluded))
	for id := range excluded {
		merged[id] = struct{}{}
	}
	for id := range b.filteredExcluded {
		merged[id] = struct{}{}
	}
	return merged
}
