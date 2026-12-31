package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/health"
	"github.com/TokenFlux/TokenRouter/internal/moderation"
	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// upstream_refusal.go keeps risk evidence for text requests whose content an
// upstream refused. Local moderation supplies the caller and prompt, and upstream
// failure events supply the refusal. The row is written after the response, or
// before the next WebSocket turn, so it does not delay the client.

// refusalWatch holds one reviewed request until its upstream outcome is known.
type refusalWatch struct {
	service ModerationPort                         // destination of the evidence
	request moderation.ContentModerationCheckInput // reviewed request
	refusal *moderation.UpstreamRefusal            // first refusal of this request
}

// watchUpstreamRefusal starts watching a reviewed request and stores the refusal
// of the previous turn. Image generation keeps its own record of refusals.
func watchUpstreamRefusal(c *gin.Context, service ModerationPort, request moderation.ContentModerationCheckInput) {
	recordUpstreamRefusal(c)
	if request.Protocol != moderation.ContentModerationProtocolOpenAIImages {
		getOrCreateOpsRequestState(c).refusalWatch = &refusalWatch{service: service, request: request}
	}
}

// observe keeps the first content refusal among the upstream failures of a
// request. It copies what it needs from body.
func (w *refusalWatch) observe(event *ops.OpsUpstreamErrorEvent, body []byte) {
	if w == nil || w.refusal != nil {
		return
	}
	status := event.UpstreamStatusCode
	if status == 0 {
		status = event.ClassifiedStatus
	}
	refusal, refused := health.ParseSafetyRefusal(event.Platform, status, body)
	if !refused {
		return
	}
	content := w.request.PreExtracted
	if content == nil {
		extracted := moderation.ExtractContentModerationInput(w.request.Protocol, w.request.Body)
		content = &extracted
	}
	w.request.Body, w.request.PreExtracted = nil, nil
	if w.request.Provider == "" {
		w.request.Provider = event.Platform
	}
	if status < http.StatusBadRequest && event.EventStatus > 0 {
		status = event.EventStatus
	}
	w.refusal = &moderation.UpstreamRefusal{
		Request:  w.request,
		Prompt:   moderation.ExtractContentModerationPromptExcerptFromInput(*content),
		Action:   moderation.ContentModerationActionUpstreamSafety,
		Category: refusal.Category, Status: status, Type: refusal.Type, Code: refusal.Code,
		Message: refusal.Message, RequestID: event.UpstreamRequestID,
	}
}

// recordUpstreamRefusal stores the refusal kept for the current request and stops
// watching it. The write survives a client that left, and a failure is only logged.
func recordUpstreamRefusal(c *gin.Context) {
	state := opsRequestStateFromContext(c)
	if state == nil || state.refusalWatch == nil {
		return
	}
	watch := state.refusalWatch
	state.refusalWatch = nil
	if watch.refusal == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), upstreamRefusalRecordTimeout)
	defer cancel()
	if err := watch.service.RecordUpstreamRefusal(ctx, *watch.refusal); err != nil {
		slog.Warn("content_moderation.upstream_refusal_record_failed", "request_id", watch.refusal.Request.RequestID, "error", err)
	}
}
