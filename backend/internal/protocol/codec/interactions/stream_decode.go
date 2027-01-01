package interactions

import (
	"bytes"
	"errors"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// stream_decode.go reads the event stream of one interaction. Each step becomes
// one output part. A step can start with part of its content, and a function call
// starts with an empty arguments object that the deltas then replace.

// StreamDecoder converts the events of one upstream stream into IR events.
type StreamDecoder struct {
	sequencer  ir.Sequencer      // orders events and closes open parts
	steps      map[int]*openStep // started steps by upstream index
	terminated bool              // whether the stream has reported its result
}

// openStep collects what the end of a step must report as a whole.
type openStep struct {
	part      ir.Part         // step type and identifiers
	text      strings.Builder // visible text or arguments received so far
	arguments string          // arguments sent with the start event
	summary   []string        // thought summary items
}

// NewStreamDecoder returns a decoder for one upstream stream.
func NewStreamDecoder() *StreamDecoder {
	return &StreamDecoder{steps: map[int]*openStep{}}
}

// Decode converts one upstream event. Event types that carry no content or
// result, such as status updates, produce no output.
func (d *StreamDecoder) Decode(frame sse.Frame) ([]ir.Event, error) {
	data := bytes.TrimSpace(frame.Data)
	if d.terminated || len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return nil, nil
	}
	var event wireEvent
	if err := unmarshal(data, &event); err != nil {
		return nil, err
	}
	index := 0
	if event.Index != nil {
		index = *event.Index
	}
	usage, err := decodeUsage(event.Usage)
	if err != nil {
		return nil, err
	}
	var events []ir.Event
	switch event.EventType {
	case "interaction.created":
		if event.Interaction == nil {
			return nil, errors.New("interaction.created has no interaction")
		}
		events = append(events, ir.Event{Kind: ir.EventResponseStart, Response: &ir.ResponseMeta{
			ID: event.Interaction.ID, Model: event.Interaction.Model, CreatedAt: parseTime(event.Interaction.Created),
		}})
	case "step.start":
		if events, err = d.start(index, event.Step); err != nil {
			return nil, err
		}
	case "step.delta":
		events = d.delta(index, event.Delta)
	case "step.stop":
		events = d.stop(index)
		if usage != nil {
			events = append(events, ir.Event{Kind: ir.EventUsage, Usage: usage})
		}
	case "interaction.completed":
		if events, err = d.complete(event.Interaction); err != nil {
			return nil, err
		}
	case "error":
		d.terminated = true
		events = []ir.Event{{Kind: ir.EventError, Err: streamError(event.Error)}}
	}
	return d.sequencer.Push(events...), nil
}

// Close ends the stream. Without a result event the client gets an error, since
// neither the answer nor its usage is known to be complete.
func (d *StreamDecoder) Close(cause error) []ir.Event {
	if d.terminated {
		return nil
	}
	d.terminated = true
	message := "upstream stream ended before the interaction completed"
	if cause != nil {
		message = cause.Error()
	}
	return d.sequencer.Push(ir.Event{Kind: ir.EventError, Err: &ir.StreamError{
		Code: "api_error", Message: message, Status: 502,
	}})
}

// NewStreamDecoder returns a decoder for the shared conversion pipeline.
func (Codec) NewStreamDecoder() *StreamDecoder { return NewStreamDecoder() }

// start opens a step and replays any content that came with it.
func (d *StreamDecoder) start(index int, raw []byte) ([]ir.Event, error) {
	var step wireStep
	if err := unmarshal(raw, &step); err != nil {
		return nil, err
	}
	if err := step.check(); err != nil {
		return nil, err
	}
	open := &openStep{}
	d.steps[index] = open
	var initial []*wireDelta
	switch step.Type {
	case stepModelOutput:
		open.part = ir.Part{Kind: ir.PartText}
		for _, block := range step.Content {
			initial = append(initial, &wireDelta{Type: contentText, Text: block.Text})
		}
	case stepThought:
		open.part = ir.Part{Kind: ir.PartReasoning, Reasoning: &ir.Reasoning{Summary: true}}
		for _, block := range step.Summary {
			initial = append(initial, &wireDelta{Type: "thought_summary", Content: &block})
		}
		initial = append(initial, &wireDelta{Type: "thought_signature", Signature: step.Signature})
	case stepFunctionCall:
		open.part = callPart(step)
		open.arguments = open.part.Call.Arguments
		open.part.Call.Arguments = ""
	default:
		open.part = opaqueStep(step.Type, raw)
	}
	skeleton := open.part.Clone()
	events := []ir.Event{{Kind: ir.EventPartStart, Index: index, Part: &skeleton}}
	for _, delta := range initial {
		events = append(events, d.delta(index, delta)...)
	}
	return events, nil
}

// delta adds content to a step. Media and unknown increments are skipped: only
// refused requests can cause them, and their tokens still appear in usage.
func (d *StreamDecoder) delta(index int, delta *wireDelta) []ir.Event {
	open := d.steps[index]
	if open == nil || delta == nil {
		return nil
	}
	var out ir.Delta
	switch open.part.Kind {
	case ir.PartText:
		if delta.Type != "" && delta.Type != contentText {
			return nil
		}
		out.Text = delta.Text
	case ir.PartReasoning:
		if delta.Signature != "" {
			open.part.Reasoning.Token = replayToken(delta.Signature)
		}
		if delta.Content == nil || delta.Content.Text == "" {
			return nil
		}
		out = ir.Delta{Text: delta.Content.Text, Segment: len(open.summary)}
		open.summary = append(open.summary, delta.Content.Text)
	case ir.PartToolCall:
		out.Arguments = delta.Arguments
	}
	if out.Text == "" && out.Arguments == "" {
		return nil
	}
	_, _ = open.text.WriteString(out.Text)
	_, _ = open.text.WriteString(out.Arguments)
	return []ir.Event{{Kind: ir.EventPartDelta, Index: index, Delta: &out}}
}

// stop closes a step with its complete content.
func (d *StreamDecoder) stop(index int) []ir.Event {
	open := d.steps[index]
	if open == nil {
		return nil
	}
	delete(d.steps, index)
	var events []ir.Event
	switch open.part.Kind {
	case ir.PartText:
		open.part.Text = open.text.String()
	case ir.PartReasoning:
		open.part.Reasoning.Segments = open.summary
	case ir.PartToolCall:
		if open.text.Len() == 0 {
			_, _ = open.text.WriteString(open.arguments)
			events = append(events, ir.Event{Kind: ir.EventPartDelta, Index: index, Delta: &ir.Delta{Arguments: open.arguments}})
		}
		open.part.Call.Arguments = open.text.String()
	}
	return append(events, ir.Event{Kind: ir.EventPartEnd, Index: index, Part: &open.part})
}

// complete reports usage and the result of the interaction.
func (d *StreamDecoder) complete(interaction *wireInteraction) ([]ir.Event, error) {
	if interaction == nil {
		return nil, errors.New("interaction.completed has no interaction")
	}
	usage, err := decodeUsage(interaction.Usage)
	if err != nil {
		return nil, err
	}
	var events []ir.Event
	if usage != nil {
		events = append(events, ir.Event{Kind: ir.EventUsage, Usage: usage})
	}
	d.terminated = true
	if failure := interaction.failure(); failure != nil {
		return append(events, ir.Event{Kind: ir.EventError, Err: failure}), nil
	}
	finish := &ir.Finish{Reason: finishReason(interaction.Status)}
	return append(events, ir.Event{Kind: ir.EventResponseEnd, Finish: finish}), nil
}
