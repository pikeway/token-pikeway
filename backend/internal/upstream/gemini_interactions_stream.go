package upstream

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/pkg/logredact"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/interactions"
	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// gemini_interactions_stream.go validates the events of a Gemini Interactions
// stream. ReadGeminiStream owns transport, deadlines, and the usage tail for both
// Gemini protocols; only the meaning of an event differs.

// acceptInteraction advances completion by one event. DONE only confirms a result
// that was already reported: without it the usage of the turn is unknown.
func (s *geminiStreamState) acceptInteraction(frame geminiStreamFrame) (GeminiStreamEvent, bool, error) {
	data := bytes.TrimSpace(frame.data)
	if bytes.Equal(data, []byte("[DONE]")) {
		if !s.result.Completed {
			return GeminiStreamEvent{}, false, newGeminiStreamError("stream_incomplete", "Upstream stream ended before completion", nil)
		}
		return GeminiStreamEvent{}, true, nil
	}
	if frame.event != "error" && !gjson.GetBytes(data, "event_type").Exists() && IsSSEHeartbeatEvent(frame.event, string(data)) {
		return GeminiStreamEvent{}, false, nil
	}
	observed, err := interactions.Observe(data)
	if err != nil {
		return GeminiStreamEvent{}, false, newGeminiStreamError("stream_invalid_json", "Upstream stream contained an invalid event", err)
	}
	if usage := interactionUsage(data); usage != nil {
		s.result.UsageJSON = usage
	}
	if observed.Failure != nil {
		return GeminiStreamEvent{}, false, NewInteractionError(observed.Failure)
	}
	s.content = s.content || observed.Semantic
	event := GeminiStreamEvent{Terminal: !s.result.Completed && observed.Completed}
	s.result.Completed = s.result.Completed || observed.Completed
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return GeminiStreamEvent{}, false, newGeminiStreamError("stream_invalid_json", "Upstream stream contained invalid JSON", err)
	}
	event.Data = compact.Bytes()
	return event, false, nil
}

// interactionUsage returns the turn's counters in the shape of a buffered
// interaction. The service reports running totals, so the last one is complete.
func interactionUsage(data []byte) []byte {
	usage := gjson.GetBytes(data, "interaction.usage")
	if !usage.IsObject() {
		usage = gjson.GetBytes(data, "usage")
	}
	if !usage.IsObject() {
		return nil
	}
	return []byte(`{"usage":` + usage.Raw + `}`)
}

// NewInteractionError converts an explicit failure for the provider error policy,
// which reads the message from the error envelope.
func NewInteractionError(failure *ir.StreamError) *GeminiStreamError {
	message := logredact.SanitizeUpstreamQueries(failure.Message)
	return &GeminiStreamError{Status: failure.Status, Kind: "upstream_error", Message: message, Body: gemini.EncodeInteractionsError(failure.Code, message)}
}
