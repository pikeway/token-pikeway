package interactions

import (
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// observe.go reads what the gateway must know about an upstream payload apart
// from its conversion: failure, completion, billable counters, and whether the
// model produced anything. A payload is a buffered interaction or a stream event.

// Observation describes one upstream payload.
type Observation struct {
	Failure    *ir.StreamError      // explicit error, or a failed or cancelled interaction
	Completed  bool                 // the interaction reached its result
	Semantic   bool                 // text, thoughts, or a function call was generated
	Model      string               // model named by the service
	UsageState protocol.UsageState  // whether usable counters were present
	Usage      *protocol.TokenUsage // counters of the whole turn so far, or nil
	// Unpriced reports counters that only server-side tools produce. Requests
	// with such tools are refused, so true means that the service changed.
	Unpriced bool
}

// Observe reads one payload. Its error reports JSON of another shape, or
// counters that cannot be billed.
func Observe(payload []byte) (Observation, error) {
	var event wireEvent
	if err := unmarshal(payload, &event); err != nil {
		return Observation{}, err
	}
	var out Observation
	usage := event.Usage
	switch event.EventType {
	case "":
		var interaction wireInteraction
		if err := unmarshal(payload, &interaction); err != nil {
			return Observation{}, err
		}
		usage = interaction.Usage
		out.Model, out.Failure = interaction.Model, interaction.failure()
		out.Completed = out.Failure == nil && interaction.Status != ""
		for _, step := range interaction.Steps {
			out.Semantic = out.Semantic || stepHasOutput(step)
		}
	case "interaction.created", "interaction.completed":
		if event.Interaction == nil {
			break
		}
		usage = event.Interaction.Usage
		out.Model, out.Failure = event.Interaction.Model, event.Interaction.failure()
		out.Completed = out.Failure == nil && event.EventType == "interaction.completed"
	case "step.start":
		out.Semantic = stepHasOutput(event.Step)
	case "step.delta":
		if delta := event.Delta; delta != nil {
			out.Semantic = delta.Text != "" || delta.Arguments != "" || delta.Content != nil && delta.Content.Text != ""
		}
	case "error":
		out.Failure = streamError(event.Error)
	}
	counters, err := decodeUsage(usage)
	if err != nil || counters == nil {
		return out, err
	}
	out.UsageState = protocol.UsageValid
	out.Usage = new(counters.ToTokenUsage())
	out.Unpriced = usage.ToolUse > 0 || len(usage.Grounding) > 0
	return out, nil
}

// stepHasOutput reports whether a step already carries generated content.
func stepHasOutput(raw []byte) bool {
	parts, err := decodeOutputStep(raw)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(parts, func(part ir.Part) bool {
		if part.Kind == ir.PartReasoning {
			return strings.Join(part.Reasoning.Segments, "") != ""
		}
		return part.Kind != ir.PartText || part.Text != ""
	})
}
