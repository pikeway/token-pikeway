package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayimage "github.com/TokenFlux/TokenRouter/internal/gateway/image"
	gatewaycapture "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/selection"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/timing"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// selection.go selects against the current group and retires abandoned providers.

func (b *textSession) Select(excluded map[int64]struct{}, pin int64) (failover.Selection, error) {
	b.reqLog.Debug("openai.provider_selecting", zap.Int("excluded_provider_count", len(excluded)))
	if b.cacheProviderID != 0 {
		// No other provider can read this cache, so a failed owner ends selection.
		if _, failed := excluded[b.cacheProviderID]; failed {
			return failover.Selection{}, scheduler.ErrNoAvailableProviders
		}
		pin = b.cacheProviderID
	}
	selectStart := time.Now()
	ctx := gatewayhttp.WithSessionFamily(b.Context(), b.c)
	if b.isCountTokens() {
		ctx = scheduler.WithSelectOnly(ctx)
	}
	if b.source == protocol.ProtocolOpenAIResponses {
		ctx = gatewayimage.WithResponsesImageSelection(ctx, b.forwardBody, b.responsesCodexClient)
		if b.responsesImageIntent {
			// Apply the explicit image-family concurrency marker only to the
			// derived selection context so request-wide forwarding stays unchanged.
			ctx = requeststate.WithOpenAIImageGenerationIntent(ctx)
		}
	}
	sessionHash, previousResponseID, forcedPlatform := b.sessionHash, b.previousResponseID, b.requestPlatform
	requiredCapability, selectExcluded := b.requiredCapability, excluded
	if b.filteredSource != "" {
		// Alternate selection never reads or binds sticky affinity and only
		// considers native Responses providers on trusted alternate hosts.
		if b.filteredSelections >= maxFilteredRetrySelections {
			return failover.Selection{}, scheduler.ErrNoAvailableProviders
		}
		b.filteredSelections++
		ctx = requeststate.WithPrefetchedStickySession(ctx, 0, 0)
		sessionHash, previousResponseID = "", ""
		forcedPlatform = capability.PlatformOpenAI
		requiredCapability = providercore.OpenAIEndpointCapabilityResponses
		selectExcluded = b.mergedFilteredExcluded(excluded)
	}
	selectionResult, scheduleDecision, err := b.bindings.Selection.SelectText(ctx, selection.TextRequest{
		RetryProviderID: pin, GroupID: b.apiKey.GroupID, RequestedModel: b.reqModel, RoutingModel: b.forwardModel,
		SessionHash: sessionHash, PreviousResponseID: previousResponseID, ForcedPlatform: forcedPlatform,
		RequiredCapability: requiredCapability, RequireCompact: b.requireCompact, Excluded: selectExcluded,
	})
	if b.c != nil && b.c.Request != nil {
		timing.ObserveSubstage(b.c.Request.Context(), "scheduler_select_ms", time.Since(selectStart))
	}
	if err != nil {
		return failover.Selection{}, err
	}
	if selectionResult == nil || selectionResult.Provider == nil {
		return failover.Selection{}, scheduler.ErrNoAvailableProviders
	}
	if pin != 0 && selectionResult.Provider.Record.ID != pin {
		if selectionResult.ReleaseFunc != nil {
			selectionResult.ReleaseFunc()
		}
		return failover.Selection{}, scheduler.ErrNoAvailableProviders
	}
	if b.filteredSource != "" {
		_, alreadyExcluded := selectExcluded[selectionResult.Provider.Record.ID]
		host := gatewaycapture.OpenAIRequestFilteredHost(selectionResult.Provider, b.filteredHosts)
		if host == "" || host == b.filteredSource || alreadyExcluded {
			// Release capacity before returning a pre-forward skip so the loop
			// excludes this candidate without acquiring or forwarding it.
			if selectionResult.ReleaseFunc != nil {
				selectionResult.ReleaseFunc()
				selectionResult.ReleaseFunc = nil
			}
			skipped := failover.NewOpenAIRequestFilteredFailure(failover.NextProviderStop)
			sel := gatewaycapture.CaptureTextSelection(selectionResult.Provider)
			sel.Available = true
			sel.Skip = &failover.AttemptFailure{Cause: skipped, Policy: skipped.RetryFailure()}
			return sel, nil
		}
		selectionResult.PreserveStickyBinding = true
		selectionResult.StickyRebindOnSuccess = false
	}
	if selectionResult.SessionReason == "" && b.selection != nil {
		// A retry on the same provider keeps the reason of the first attempt.
		selectionResult.SessionReason = b.selection.SessionReason
	}
	b.selection = selectionResult
	if id := selectionResult.Provider.Record.ID; id != b.stickyProviderID && !selectionResult.PreserveStickyBinding && !b.isCountTokens() {
		b.tentativeProviderIDs = append(b.tentativeProviderIDs, id)
	}
	if b.sessionAttempts != nil && b.bindings.Sessions.Track != nil && b.filteredSource == "" {
		b.bindings.Sessions.Track(b.sessionAttempts, b.selection.Provider, b.sessionHash)
	}
	if b.previousResponseID != "" {
		b.reqLog.Debug("openai.provider_selected_with_previous_response_id", zap.Int64("provider_id", b.selection.Provider.Record.ID))
	}
	b.reqLog.Debug("openai.provider_schedule_decision",
		zap.String("layer", scheduleDecision.Layer),
		zap.Bool("sticky_previous_hit", scheduleDecision.StickyPreviousHit),
		zap.Bool("sticky_session_hit", scheduleDecision.StickySessionHit),
		zap.Int("candidate_count", scheduleDecision.CandidateCount),
		zap.Int("top_k", scheduleDecision.TopK),
		zap.Int64("latency_ms", scheduleDecision.LatencyMs),
		zap.Float64("load_skew", scheduleDecision.LoadSkew),
	)
	b.provider = b.selection.Provider
	if b.provider.Record.ID != b.reportedFailureProviderID {
		b.reportedFailureProviderID = 0
	}
	if b.source == protocol.ProtocolGeminiGenerateContent {
		b.observeGeminiTarget()
	}
	if b.previousResponseID != "" && !gatewaycapture.ExecutionProtocolTarget(b.provider).SupportsHTTPResponsesContinuation() {
		// Continuation references require an eligible native Responses route.
		// Release the rejected target so failed admission cannot retain provider capacity.
		if b.selection.ReleaseFunc != nil {
			b.selection.ReleaseFunc()
			b.selection.ReleaseFunc = nil
		}
		if b.sessionAttempts != nil {
			b.sessionAttempts.Abandon(b.provider.Record.ID)
		}
		skipped := &failover.UpstreamFailoverError{
			StatusCode: http.StatusBadRequest,
			Stage:      failover.GatewayFailureStageInference,
			Scope:      failover.GatewayFailureScopeRequest,
			Reason:     failover.OpenAIHTTPContinuationUnsupportedReason,
		}
		b.reqLog.Debug("openai.provider_skipped_http_continuation_unsupported",
			zap.Int64("provider_id", b.provider.Record.ID),
			zap.String("provider_type", b.provider.Record.Type),
		)
		picked := b.selectedView()
		picked.Skip = &failover.AttemptFailure{Cause: skipped, Policy: skipped.RetryFailure()}
		return picked, nil
	}
	if b.filteredSource == "" {
		b.sessionHash = gatewayhttp.EnsureOpenAIPoolModeSessionHash(b.sessionHash, b.provider)
	}
	b.reqLog.Debug("openai.provider_selected", zap.Int64("provider_id", b.provider.Record.ID), zap.String("provider_name", b.provider.Record.Name))
	gatewayhttp.SetOpsSelectedProvider(b.c, b.provider.Record.RoutingSnapshot())

	return b.selectedView(), nil
}

func (b *textSession) selectedView() failover.Selection {
	selected := gatewaycapture.CaptureTextSelectionForResult(b.selection, b.provider)
	selected.Available = true
	return selected
}

// Switched retires affinity and logs only non-secret proxy metadata.
func (b *textSession) Switched(failure *failover.AttemptFailure, count, limit int) {
	b.switchCount = count
	fields := []zap.Field{zap.Int64("provider_id", b.provider.Record.ID), zap.Int("upstream_status", failure.Policy.StatusCode), zap.Int("switch_count", count), zap.Int("max_switches", limit)}
	b.reqLog.Warn("openai.upstream_failover_switching", gatewayhttp.AppendOpenAIProviderProxyLogFields(fields, b.provider)...)

	if b.sessionAttempts != nil && b.provider != nil {
		b.sessionAttempts.Abandon(b.provider.Record.ID)
	}
	if b.bindings.Selection.RecordOpenAIProviderSwitchForSelection != nil {
		b.bindings.Selection.RecordOpenAIProviderSwitchForSelection(b.selection)
	}
}

// TempUnscheduleRetryableError applies provider cooldowns after the pool
// retry window. The health service excludes transient and pool failures.
func (b *textSession) TempUnscheduleRetryableError(ctx context.Context, id int64, failure *failover.AttemptFailure) {
	if b.bindings.Selection.TempUnschedule == nil {
		return
	}
	if original, ok := errors.AsType[*failover.UpstreamFailoverError](failure.Cause); ok {
		b.bindings.Selection.TempUnschedule(ctx, id, original)
	}
}
