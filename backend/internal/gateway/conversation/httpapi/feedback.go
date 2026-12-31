package httpapi

import (
	"context"

	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// feedback.go reports scheduling observations for the selected provider.

// Success reports the observed scheduling outcome, updates eligible OAuth quota
// headers, and rebinds health-escaped session affinity when upstream forwarding
// succeeded. The result's SucceededForScheduling decision
// and optional TTFT latency drive feedback independently of completion
// recording.
func (b *textSession) Success() {
	if b.isCountTokens() || b.result == nil {
		return
	}
	ttft := b.result.Timings.TTFTMs()
	if b.provider.View().IsOpenAI() && b.provider.Record.Type == capability.ProviderTypeOAuth && b.bindings.Selection.UpdateCodexUsageSnapshotFromHeaders != nil {
		b.bindings.Selection.UpdateCodexUsageSnapshotFromHeaders(b.Context(), b.provider.Record.ID, b.result.ResponseHeaders)
	}
	succeeded := b.result.SucceededForScheduling()
	b.reportAttemptScheduleResult(gatewayhttp.OpenAIProviderScheduleModel(b.c, b.provider, b.forwardModel, b.requireCompact, b.result), succeeded, ttft, 0)
	if succeeded {
		b.rebindEscapedStickySession()
		b.bindCompaction()
		b.rememberSessionFamily()
	}
}

// rememberSessionFamily lets sessions spawned by this one find its provider.
func (b *textSession) rememberSessionFamily() {
	if b.filteredSource != "" {
		return
	}
	remember := b.bindings.Sessions.RememberFamily
	if remember == nil || b.apiKey == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(gatewayhttp.WithSessionFamily(b.Context(), b.c)), stickyWriteTimeout)
	defer cancel()
	if err := remember(ctx, b.apiKey.GroupID, b.provider.Record.ID); err != nil {
		b.reqLog.Warn("gateway.remember_session_family_failed", zap.Int64("provider_id", b.provider.Record.ID), zap.Error(err))
	}
}

func (b *textSession) reportAttemptScheduleResult(
	model string,
	success bool,
	ttftMs *int,
	statusCode int,
	observedErr ...error,
) {
	var err error
	if len(observedErr) > 0 {
		err = observedErr[0]
	}
	if !success {
		// Suppress negative scheduler samples when the rejection comes from the
		// caller's payload, cancellation, or shared configuration rather than the
		// selected upstream provider.
		if shouldSkipScheduleFailure(err, statusCode) {
			return
		}
		if b.provider != nil && b.reportedFailureProviderID == b.provider.Record.ID {
			if err != nil && b.bindings.Selection.ObserveOpenAIProviderHealthFailure != nil && b.c != nil && b.c.Request != nil {
				// Keep API-key health counting updated while suppressing
				// duplicate EWMA penalties across same-provider pool retries.
				b.bindings.Selection.ObserveOpenAIProviderHealthFailure(b.c.Request.Context(), b.provider, err)
			}
			return
		}
		if b.provider != nil {
			b.reportedFailureProviderID = b.provider.Record.ID
		}
	} else {
		b.reportedFailureProviderID = 0
	}

	if b.bindings.Selection.ReportSelection != nil && b.provider != nil {
		if !success && err != nil && b.bindings.Selection.ObserveOpenAIProviderHealthFailure != nil && b.c != nil && b.c.Request != nil {
			b.bindings.Selection.ObserveOpenAIProviderHealthFailure(b.c.Request.Context(), b.provider, err)
		}
		b.bindings.Selection.ReportSelection(b.selection, b.provider.Record.ID, model, success, ttftMs)
	}
}

// rebindEscapedStickySession moves the stored session affinity to the serving
// provider after a health-escaped request succeeds. A binding that another
// request wrote in the meantime stays, and store errors are only logged.
func (b *textSession) rebindEscapedStickySession() {
	if b.selection == nil || !b.selection.StickyRebindOnSuccess || b.provider == nil {
		return
	}
	from := append([]int64{b.stickyProviderID}, b.tentativeProviderIDs...)
	b.replaceStickySession(scheduler.StickyReplacement{From: from, To: b.provider.Record.ID, Absent: true})
}

// bindCompaction binds a compaction item in the served answer to the provider
// that produced it. The next request replaces its history with that item, and
// no other account can read it.
func (b *textSession) bindCompaction() {
	if b.provider == nil || b.filteredSource != "" {
		return
	}
	if hash := gatewayhttp.OpenAICompactionSessionHash(b.c, b.body, b.grokAffinity); hash != "" {
		b.replaceSticky(hash, scheduler.StickyReplacement{To: b.provider.Record.ID, Absent: true})
	}
}

// shouldSkipScheduleFailure reports whether a failed attempt stems
// from client validation, cancellation, local policy, or shared configuration
// rather than upstream provider health.
func shouldSkipScheduleFailure(err error, statusCode int) bool {
	return gatewayhttp.IsAnthropicBetaBlockedError(err) || !failover.IsProviderFault(err, statusCode)
}

func (b *textSession) Completed(switchCount int) {
	b.reqLog.Debug("gateway.request_completed",
		zap.Int64("provider_id", b.provider.Record.ID),
		zap.Int("switch_count", switchCount),
	)
}
