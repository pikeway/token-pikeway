package interactions

import (
	"encoding/json/jsontext"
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
	// Images counts the final images by step. Snapshot tells that the payload
	// repeats the whole reply instead of adding to it.
	Images   map[int]ImageTally
	Snapshot bool
}

// ImageTally counts the images of one model_output step.
type ImageTally struct {
	Raster int // PNG, JPEG, and other bitmaps, including layers
	SVG    int // vector drawings
}

// ImageCounter adds up the final images of one reply. Its zero value is ready.
type ImageCounter struct {
	steps    map[int]ImageTally // images received by step
	snapshot int                // images of a complete reply
}

// billable counts a drawing and its flattened bitmap preview once. The service
// does not link the two, but it delivers them in the same step.
func (t ImageTally) billable() int { return max(t.Raster, t.SVG) }

// Add records one payload and returns the number of images so far.
func (c *ImageCounter) Add(observed Observation) int {
	total := func(steps map[int]ImageTally) (sum int) {
		for _, tally := range steps {
			sum += tally.billable()
		}
		return sum
	}
	if observed.Snapshot {
		c.snapshot = max(c.snapshot, total(observed.Images))
	} else {
		for step, tally := range observed.Images {
			if c.steps == nil {
				c.steps = map[int]ImageTally{}
			}
			previous := c.steps[step]
			c.steps[step] = ImageTally{Raster: previous.Raster + tally.Raster, SVG: previous.SVG + tally.SVG}
		}
	}
	return max(c.snapshot, total(c.steps))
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
		out.addSteps(interaction.Steps)
	case "interaction.created", "interaction.completed":
		if event.Interaction == nil {
			break
		}
		usage = event.Interaction.Usage
		out.Model, out.Failure = event.Interaction.Model, event.Interaction.failure()
		out.Completed = out.Failure == nil && event.EventType == "interaction.completed"
		out.addSteps(event.Interaction.Steps)
	case "step.start":
		out.Semantic = stepHasOutput(event.Step)
		out.addImages(event.Index, stepImages(event.Step))
	case "step.delta":
		if isNull(event.Delta) {
			break
		}
		var delta wireDelta
		if err := unmarshal(event.Delta, &delta); err != nil {
			return Observation{}, err
		}
		images := imagesOf(event.Delta)
		out.Semantic = delta.Text != "" || delta.Arguments != "" || images != (ImageTally{}) || blockHasOutput(delta.Content)
		out.addImages(event.Index, images)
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

// addSteps counts the images of a complete reply.
func (o *Observation) addSteps(steps []jsontext.Value) {
	o.Snapshot = true
	for i, step := range steps {
		o.addImages(&i, stepImages(step))
	}
}

func (o *Observation) addImages(step *int, tally ImageTally) {
	if tally == (ImageTally{}) {
		return
	}
	if o.Images == nil {
		o.Images = map[int]ImageTally{}
	}
	index := 0
	if step != nil {
		index = *step
	}
	o.Images[index] = tally
}

// stepImages counts the images of an answer. Drafts inside a thought are free.
func stepImages(raw []byte) (total ImageTally) {
	var step wireStep
	if unmarshal(raw, &step) != nil || step.Type != stepModelOutput {
		return total
	}
	for _, block := range step.Content {
		tally := imagesOf(block)
		total.Raster += tally.Raster
		total.SVG += tally.SVG
	}
	return total
}

// imagesOf counts a content block or delta that holds an image.
func imagesOf(raw []byte) ImageTally {
	var block wireImage
	if unmarshal(raw, &block) != nil || block.Type != contentImage || block.Data == "" && block.URI == "" {
		return ImageTally{}
	}
	if strings.EqualFold(strings.TrimSpace(block.MIMEType), mimeSVG) {
		return ImageTally{SVG: 1}
	}
	return ImageTally{Raster: 1}
}

// blockHasOutput reports whether a thought summary block holds text or a draft.
func blockHasOutput(raw jsontext.Value) bool {
	if isNull(raw) {
		return false
	}
	var block wireText
	return unmarshal(raw, &block) == nil && block.Text != "" || imagesOf(raw) != (ImageTally{})
}

// stepHasOutput reports whether a step already carries generated content.
func stepHasOutput(raw []byte) bool {
	parts, err := decodeOutputStep(raw)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(parts, func(part ir.Part) bool {
		if part.Kind == ir.PartReasoning {
			return strings.Join(part.Reasoning.Segments, "") != "" || !part.Extra.IsZero()
		}
		return part.Kind != ir.PartText || part.Text != ""
	})
}
