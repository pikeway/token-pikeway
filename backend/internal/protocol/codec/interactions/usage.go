package interactions

import (
	"fmt"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// usage.go maps token counts. The service reports inclusive input with its cached
// part, and output without thoughts; thoughts cost the same as output. IR keeps
// fresh input, cache reads, and output including thoughts apart.
//
// Two counters have no IR field: tool-use tokens and grounding calls. Only
// server-side tools produce them, and requests with such tools are refused.

// wireUsage holds the token counters of a turn.
type wireUsage struct {
	TotalTokens      int64           `json:"total_tokens"`                       // sum of all counters
	Input            int64           `json:"total_input_tokens"`                 // prompt, including cached tokens
	InputByModality  []wireModality  `json:"input_tokens_by_modality,omitzero"`  // prompt split by kind
	Cached           int64           `json:"total_cached_tokens"`                // cached part of the prompt
	CachedByModality []wireModality  `json:"cached_tokens_by_modality,omitzero"` // cached part split by kind
	Output           int64           `json:"total_output_tokens"`                // answer without thoughts
	OutputByModality []wireModality  `json:"output_tokens_by_modality,omitzero"` // answer split by kind
	ToolUse          int64           `json:"total_tool_use_tokens"`              // prompts of server-side tools
	Thought          int64           `json:"total_thought_tokens"`               // thoughts, billed as output
	Grounding        []wireGrounding `json:"grounding_tool_count,omitzero"`      // server-side searches
}

// wireModality is the token count of one content kind.
type wireModality struct {
	Modality string `json:"modality"` // text, image, audio, video, or document
	Tokens   int64  `json:"tokens"`   // tokens of that kind
}

// wireGrounding is the number of calls of one server-side search tool.
type wireGrounding struct {
	Type  string `json:"type"`  // search tool
	Count int64  `json:"count"` // calls made
}

// decodeUsage returns nil when the service reported no usage. Negative counters
// are an error rather than a smaller bill.
func decodeUsage(wire *wireUsage) (*ir.Usage, error) {
	if wire == nil {
		return nil, nil
	}
	for _, count := range []int64{wire.TotalTokens, wire.Input, wire.Cached, wire.Output, wire.ToolUse, wire.Thought} {
		if count < 0 {
			return nil, fmt.Errorf("interactions usage has a negative counter: %d", count)
		}
	}
	return &ir.Usage{
		Input:          max(wire.Input-wire.Cached, 0),
		CacheRead:      wire.Cached,
		Output:         wire.Output + wire.Thought,
		Reasoning:      wire.Thought,
		ImageInput:     tokensOf(wire.InputByModality, "image"),
		ImageCacheRead: min(tokensOf(wire.CachedByModality, "image"), wire.Cached),
		ImageOutput:    tokensOf(wire.OutputByModality, "image"),
		AudioInput:     tokensOf(wire.InputByModality, "audio"),
		AudioOutput:    tokensOf(wire.OutputByModality, "audio"),
	}, nil
}

// encodeUsage reports the counters of usage to the client.
func encodeUsage(usage *ir.Usage) *wireUsage {
	if usage == nil {
		return nil
	}
	input, output := usage.InclusiveInputTokens(), max(usage.Output-usage.Reasoning, 0)
	return &wireUsage{
		TotalTokens:      input + output + usage.Reasoning,
		Input:            input,
		InputByModality:  splitModalities(input, usage.ImageInput, usage.AudioInput),
		Cached:           usage.CacheRead,
		CachedByModality: splitModalities(usage.CacheRead, usage.ImageCacheRead, 0),
		Output:           output,
		OutputByModality: splitModalities(output, usage.ImageOutput, usage.AudioOutput),
		Thought:          usage.Reasoning,
	}
}

func tokensOf(counts []wireModality, modality string) (total int64) {
	for _, count := range counts {
		if count.Modality == modality {
			total += max(count.Tokens, 0)
		}
	}
	return total
}

// splitModalities lists the nonzero kinds; what is not media is text.
func splitModalities(total, image, audio int64) (out []wireModality) {
	for _, count := range []wireModality{{"text", total - image - audio}, {"image", image}, {"audio", audio}} {
		if count.Tokens > 0 {
			out = append(out, count)
		}
	}
	return out
}
