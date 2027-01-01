package gemini

import (
	"context"

	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/interactions"
	geminiwire "github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// interactions.go reads billing and outcome facts for the two Gemini protocols.
// Converted responses share transport, failure policy, and delivery; only the
// payload shape differs between generateContent and the Interactions endpoint.

// observeInteraction adds the evidence of one Interactions payload to result.
// Counters are running totals, so each report replaces the previous one.
func observeInteraction(ctx context.Context, payload []byte, result *upstream.AttemptResult, model *protocol.ResponseModelObserver, images *interactions.ImageCounter) {
	observed, err := interactions.Observe(payload)
	if err != nil {
		result.UsageState = max(result.UsageState, protocol.UsageInvalid)
		return
	}
	model.Observe(observed.Model, observed.Completed)
	result.Served = result.Served || observed.Semantic
	result.ObservedImages = images.Add(observed)
	result.UsageState = max(result.UsageState, observed.UsageState)
	if observed.Usage != nil {
		result.HasUsage = true
		result.Usage = *observed.Usage
	}
	if observed.Unpriced && observed.Completed {
		logging.FromContext(ctx).Warn("gemini.interactions_unpriced_usage", zap.String("request_id", result.RequestID))
	}
}

// usage returns the billable counters of a payload, or nil without any.
func (s *ResponseAdapter) usage(payload []byte) *protocol.TokenUsage {
	if !s.Options.Stream.Interactions {
		return ExtractGeminiUsage(payload)
	}
	if len(payload) == 0 {
		return nil
	}
	observed, err := interactions.Observe(payload)
	if err != nil {
		return nil
	}
	return observed.Usage
}

// inlineError returns the failure that an HTTP 200 body reports, or nil.
func (s *ResponseAdapter) inlineError(body []byte) *upstream.GeminiStreamError {
	if !s.Options.Stream.Interactions {
		return extractInlineGeminiStreamError(body)
	}
	observed, err := interactions.Observe(body)
	if err != nil || observed.Failure == nil {
		return nil
	}
	return upstream.NewInteractionError(observed.Failure)
}

// semantic reports whether a payload carries model output.
func (s *ResponseAdapter) semantic(payload []byte) bool {
	if !s.Options.Stream.Interactions {
		return geminiwire.ObservePayload(payload).Semantic
	}
	observed, err := interactions.Observe(payload)
	return err == nil && observed.Semantic
}
