package convert

import (
	"cmp"
	"slices"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/chat"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// restoreChatThinking turns the reasoning_details that Chat clients send back
// into the signed thinking they carry. Claude needs its own thinking blocks
// before the tool calls they led to. A signed block replaces the plain copy of
// the reasoning in the same message. Other targets keep the plain copy.
func restoreChatThinking(req *ir.Request, coords *sourceCoords, route Route) {
	if route.Client != protocol.ProtocolOpenAIChatCompletions || route.Upstream != protocol.ProtocolAnthropicMessages ||
		route.Dialect.ReplayScheme != ir.SchemeAnthropic {
		return
	}
	for m := range req.Messages {
		msg := &req.Messages[m]
		if msg.Role != ir.RoleAssistant {
			continue
		}
		raw, ok := msg.Extra.Take("reasoning_details")
		if !ok {
			continue
		}
		details := chat.DecodeReasoningDetails(raw)
		if len(details) == 0 {
			continue
		}
		slices.SortStableFunc(details, func(a, b chat.ReasoningDetail) int { return cmp.Compare(a.Index, b.Index) })
		parts := make([]ir.Part, 0, len(details)+len(msg.Parts))
		var indices []int
		for _, detail := range details {
			parts = append(parts, ir.Part{Kind: ir.PartReasoning, Reasoning: &ir.Reasoning{Token: &ir.ReplayToken{Data: detail.Data}}})
			indices = append(indices, 0)
		}
		for p, part := range msg.Parts {
			if part.Kind != ir.PartReasoning {
				parts = append(parts, part)
				indices = append(indices, coords.partIdx[m][p])
			}
		}
		msg.Parts, coords.partIdx[m] = parts, indices
	}
}
