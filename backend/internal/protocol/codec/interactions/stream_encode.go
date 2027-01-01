package interactions

import (
	"encoding/json/jsontext"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// stream_encode.go writes the client's event stream. Signatures are known at the
// end of a part, so they follow the content as their own delta, like the service
// sends them.

// StreamEncoder writes one client stream.
type StreamEncoder struct {
	view        ir.ClientView   // client model, clock, and ID source
	interaction wireInteraction // resource repeated in the first and last event
	usage       *ir.Usage       // latest cumulative usage
	open        ir.PartKind     // kind of the step being written
	terminated  bool            // whether the result was written
}

// NewStreamEncoder returns an encoder for one client stream.
func NewStreamEncoder(view ir.ClientView) *StreamEncoder { return &StreamEncoder{view: view} }

// NewStreamEncoder returns an encoder for the shared conversion pipeline.
func (Codec) NewStreamEncoder(view ir.ClientView) *StreamEncoder { return NewStreamEncoder(view) }

// Encode converts one IR event into client events. Input after the result is ignored.
func (e *StreamEncoder) Encode(event ir.Event) ([]sse.Frame, []ir.Loss, error) {
	if e.terminated {
		return nil, nil, nil
	}
	var frames []sse.Frame
	var err error
	emit := func(semantic bool, wire wireEvent) {
		if err != nil {
			return
		}
		var data []byte
		if data, err = marshal(wire); err == nil {
			frames = append(frames, sse.Frame{Event: wire.EventType, Data: data, Semantic: semantic})
		}
	}
	index := new(event.Index)
	emitDelta := func(delta wireDelta) {
		var raw jsontext.Value
		if raw, err = marshal(delta); err == nil {
			emit(true, wireEvent{EventType: "step.delta", Index: index, Delta: raw})
		}
	}
	switch event.Kind {
	case ir.EventResponseStart:
		e.interaction = newInteraction(*event.Response, e.view)
		e.interaction.Status = statusInProgress
		created := e.interaction
		created.Updated = ""
		emit(false, wireEvent{EventType: "interaction.created", Interaction: &created})
		emit(false, wireEvent{EventType: "interaction.status_update", InteractionID: created.ID, Status: statusInProgress})
	case ir.EventPartStart:
		var step jsontext.Value
		if step, err = startStep(*event.Part); err != nil {
			return nil, nil, err
		}
		e.open = event.Part.Kind
		emit(e.open == ir.PartToolCall, wireEvent{EventType: "step.start", Index: index, Step: step})
	case ir.EventPartDelta:
		if event.Delta.Opaque != nil {
			emit(true, wireEvent{EventType: "step.delta", Index: index, Delta: event.Delta.Opaque.Raw})
			break
		}
		delta := wireDelta{Type: contentText, Text: event.Delta.Text}
		switch e.open {
		case ir.PartReasoning:
			delta = wireDelta{Type: "thought_summary"}
			if delta.Content, err = textBlock(event.Delta.Text); err != nil {
				return nil, nil, err
			}
		case ir.PartToolCall:
			delta = wireDelta{Type: "arguments_delta", Arguments: event.Delta.Arguments}
		}
		emitDelta(delta)
	case ir.EventPartEnd:
		if part := event.Part; part.Kind == ir.PartReasoning && part.Reasoning != nil && tokenData(part.Reasoning.Token) != "" {
			emitDelta(wireDelta{Type: "thought_signature", Signature: tokenData(part.Reasoning.Token)})
		}
		emit(false, wireEvent{EventType: "step.stop", Index: index})
	case ir.EventUsage:
		e.usage = event.Usage.Clone()
	case ir.EventResponseEnd:
		e.terminated = true
		completed := e.interaction
		completed.Status = statusOf(event.Finish.Reason)
		completed.Usage = encodeUsage(e.usage)
		emit(false, wireEvent{EventType: "interaction.completed", Interaction: &completed})
		frames = append(frames, sse.Frame{Event: "done", Data: []byte("[DONE]"), Terminal: true})
	case ir.EventError:
		e.terminated = true
		code := event.Err.Code
		if code == "" {
			code = "api_error"
		}
		emit(false, wireEvent{EventType: "error", Error: &wireError{Code: code, Message: event.Err.Message}})
		if len(frames) > 0 {
			frames[len(frames)-1].Terminal = true
		}
	}
	return frames, nil, err
}

// startStep writes the header of a step without the content that deltas carry.
func startStep(part ir.Part) (jsontext.Value, error) {
	switch part.Kind {
	case ir.PartOpaque:
		return part.Opaque.Raw, nil
	case ir.PartReasoning:
		return marshal(wireStep{Type: stepThought})
	case ir.PartToolCall:
		part.Call = new(*part.Call)
		part.Call.Arguments = ""
		return encodeStep(part)
	default:
		return marshal(wireStep{Type: stepModelOutput})
	}
}
