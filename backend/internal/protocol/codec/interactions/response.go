package interactions

import (
	"errors"
	"strings"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// response.go converts buffered interactions and the error objects shared with
// streams. A step type outside the supported subset is passed on as received, so
// the client can see it, although a later request with that step is refused.

// DecodeResponse parses a buffered interaction. An error envelope and a failed
// or cancelled interaction are returned as *ir.StreamError.
func DecodeResponse(body []byte) (*ir.Response, error) {
	var wire wireInteraction
	if err := unmarshal(body, &wire); err != nil {
		return nil, err
	}
	if failure := wire.failure(); failure != nil {
		return nil, failure
	}
	if wire.Status == "" {
		return nil, errors.New("interactions response has no status")
	}
	usage, err := decodeUsage(wire.Usage)
	if err != nil {
		return nil, err
	}
	resp := &ir.Response{
		ID:        wire.ID,
		Model:     wire.Model,
		CreatedAt: parseTime(wire.Created),
		Parts:     []ir.Part{},
		Finish:    ir.Finish{Reason: finishReason(wire.Status)},
		Usage:     usage,
	}
	for _, raw := range wire.Steps {
		parts, err := decodeOutputStep(raw)
		if err != nil {
			return nil, err
		}
		resp.Parts = append(resp.Parts, parts...)
	}
	if err := ir.ValidateResponse(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// DecodeResponse parses a buffered interaction for the shared conversion pipeline.
func (Codec) DecodeResponse(body []byte) (*ir.Response, error) { return DecodeResponse(body) }

// EncodeResponse writes a buffered interaction under the client's model name.
func EncodeResponse(resp *ir.Response, view ir.ClientView) ([]byte, []ir.Loss, error) {
	if resp == nil {
		return nil, nil, errors.New("encode interactions response: nil response")
	}
	out := newInteraction(ir.ResponseMeta{ID: resp.ID, Model: resp.Model, CreatedAt: resp.CreatedAt}, view)
	out.Status = statusOf(resp.Finish.Reason)
	out.Usage = encodeUsage(resp.Usage)
	for _, part := range resp.Parts {
		raw, err := encodeStep(part)
		if err != nil {
			return nil, nil, err
		}
		out.Steps = append(out.Steps, raw)
	}
	body, err := marshal(out)
	return body, nil, err
}

// EncodeResponse writes a buffered interaction for the shared conversion pipeline.
func (Codec) EncodeResponse(resp *ir.Response, view ir.ClientView) ([]byte, []ir.Loss, error) {
	return EncodeResponse(resp, view)
}

// failure returns the error of an interaction that produced no usable result.
func (w *wireInteraction) failure() *ir.StreamError {
	if w.Error == nil && w.Status != statusFailed && w.Status != statusCancelled {
		return nil
	}
	if w.Error == nil {
		return streamError(&wireError{Message: "interaction " + w.Status})
	}
	return streamError(w.Error)
}

// streamError adds the HTTP status that the service documents for the code.
func streamError(wire *wireError) *ir.StreamError {
	out := &ir.StreamError{Code: "api_error", Message: "upstream interaction failed"}
	if wire != nil && wire.Message != "" {
		out.Message = wire.Message
	}
	if wire != nil && wire.Code != "" {
		out.Code = wire.Code
	}
	out.Status = gemini.InteractionsErrorStatus(out.Code)
	return out
}

// newInteraction starts a client-side interaction resource.
func newInteraction(meta ir.ResponseMeta, view ir.ClientView) wireInteraction {
	created := meta.CreatedAt
	if created == 0 {
		created = view.Runtime.NowUnix()
	}
	id := meta.ID
	if id == "" {
		id = view.Runtime.NextID("interaction", "interaction_0")
	}
	stamp := time.Unix(created, 0).UTC().Format(time.RFC3339)
	return wireInteraction{ID: id, Object: objectType, Model: clientModel(view, meta.Model), Created: stamp, Updated: stamp}
}

// decodeOutputStep converts one generated step. Text blocks become one part each.
func decodeOutputStep(raw []byte) ([]ir.Part, error) {
	var step wireStep
	if err := unmarshal(raw, &step); err != nil {
		return nil, err
	}
	if err := step.check(); err != nil {
		return nil, err
	}
	switch step.Type {
	case stepModelOutput:
		parts := make([]ir.Part, 0, len(step.Content))
		for _, content := range step.Content {
			var block wireText
			if err := unmarshal(content, &block); err != nil {
				return nil, err
			}
			// Images stay with the text, preview, and layers of the same step.
			if block.Type != contentText {
				return []ir.Part{opaqueStep(step.Type, raw)}, nil
			}
			parts = append(parts, textPart(block))
		}
		return parts, nil
	case stepThought:
		part, err := thoughtPart(step)
		return []ir.Part{part}, err
	case stepFunctionCall:
		return []ir.Part{callPart(step)}, nil
	default:
		return []ir.Part{opaqueStep(step.Type, raw)}, nil
	}
}

// check reports an upstream step that no client could use or send back.
func (s wireStep) check() error {
	if s.Type == "" {
		return errors.New("interactions step has no type")
	}
	if s.Type == stepFunctionCall && strings.TrimSpace(s.Name) == "" {
		return errors.New("interactions function call has no name")
	}
	return nil
}

func opaqueStep(kind string, raw []byte) ir.Part {
	return ir.Part{Kind: ir.PartOpaque, Opaque: &ir.OpaqueItem{Origin: protocol.ProtocolGeminiInteractions, Type: kind, Raw: compact(raw)}}
}

// encodeStep writes one output part as a complete step.
func encodeStep(part ir.Part) ([]byte, error) {
	if part.Kind == ir.PartOpaque && part.Opaque != nil {
		return part.Opaque.Raw, nil
	}
	step, err := encodeOutputStep(part)
	if err != nil {
		return nil, err
	}
	return marshal(step)
}

// finishReason maps an interaction status.
func finishReason(status string) ir.FinishReason {
	switch status {
	case statusCompleted:
		return ir.FinishStop
	case statusRequiresAction:
		return ir.FinishToolCalls
	case statusIncomplete, statusContinuation:
		// Continuation needs a stored interaction, so the turn simply ends early.
		return ir.FinishLength
	case statusFailed, statusCancelled:
		return ir.FinishError
	default:
		return ir.FinishOther
	}
}

// statusOf is the inverse of finishReason for client replies.
func statusOf(reason ir.FinishReason) string {
	switch reason {
	case ir.FinishToolCalls:
		return statusRequiresAction
	case ir.FinishLength, ir.FinishPause, ir.FinishContentFilter, ir.FinishOther:
		return statusIncomplete
	case ir.FinishError:
		return statusFailed
	default:
		return statusCompleted
	}
}

func parseTime(value string) int64 {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return 0
	}
	return parsed.Unix()
}
