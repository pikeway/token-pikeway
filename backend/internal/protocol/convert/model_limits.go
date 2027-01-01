package convert

import (
	"fmt"
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// model_limits.go changes converted requests that the selected model refuses
// although the protocol allows them. Requests in the upstream's own protocol are
// never changed: their client addressed that model and can correct itself.

const (
	// continueTurnText closes a conversation that ended with an assistant turn.
	// Anthropic recommends this wording in place of a prefilled answer.
	continueTurnText = "Continue from where you left off."

	// jsonSchemaInstruction asks in words for the output a response schema would enforce.
	jsonSchemaInstruction = "You must format your entire response as valid JSON that conforms strictly to the following JSON schema:\n%s\n" +
		"Do not include any explanations, markdown code blocks (such as ```json), or any text outside of the JSON object."
)

// adaptToModelLimits applies the limits of Claude and Gemini models that concern
// whole turns and tool selection.
func adaptToModelLimits(req *ir.Request, coords *sourceCoords, route Route) []ir.Loss {
	var losses []ir.Loss
	if route.Upstream == protocol.ProtocolAnthropicMessages {
		losses = append(losses, omitDisallowedTools(req, coords)...)
	}
	if route.Dialect.RejectsForcedTools {
		losses = append(losses, relaxForcedTools(req, coords, route.Upstream)...)
	}
	return append(losses, closeFinalModelTurn(req, coords, route.Dialect.RejectsFinalModelTurn)...)
}

// relaxForcedTools lets the model decide about tool calls. On Antigravity it also
// turns a response schema into an instruction, because the upstream would enforce
// the schema with a forced call.
func relaxForcedTools(req *ir.Request, coords *sourceCoords, upstream protocol.ProtocolID) []ir.Loss {
	var losses []ir.Loss
	if upstream == protocol.ProtocolGeminiGenerateContent && req.Output != nil && len(req.Output.Schema) > 0 {
		req.System = append(slices.Clone(req.System), ir.Part{
			Kind: ir.PartText,
			Text: fmt.Sprintf(jsonSchemaInstruction, req.Output.Schema),
		})
		coords.systemIdx = append(coords.systemIdx, -1)
		req.Output = nil
		if req.ToolChoice == nil || req.ToolChoice.Mode == ir.ToolChoiceAuto {
			// Without a choice Antigravity requests carry VALIDATED, which constrains
			// calls the same way.
			req.ToolChoice = &ir.ToolChoice{Mode: ir.ToolChoiceAuto}
		}
		losses = append(losses, ir.Loss{Kind: ir.LossOutputFormatApproximated, Path: "output", Detail: "system_prompt"})
	}
	if choice := req.ToolChoice; choice != nil && (choice.Mode == ir.ToolChoiceRequired || choice.Mode == ir.ToolChoiceTool) {
		req.ToolChoice = &ir.ToolChoice{Mode: ir.ToolChoiceAuto}
		losses = append(losses, ir.Loss{Kind: ir.LossToolChoiceApproximated, Path: "tool_choice"})
	}
	return losses
}

// omitDisallowedTools removes declarations outside an allowed_tools selection.
// Messages has no such selection, so the model could call any declared tool.
// Requests stay as they are when a selected tool is not declared or when loaded
// tool references could point to a removed declaration.
func omitDisallowedTools(req *ir.Request, coords *sourceCoords) []ir.Loss {
	if req.ToolChoice == nil || len(req.ToolChoice.AllowedTools) == 0 {
		return nil
	}
	allowed := req.ToolChoice.AllowedTools
	for _, ref := range allowed {
		if !slices.ContainsFunc(req.Tools, func(t ir.Tool) bool { return selectsTool(ref, t) }) {
			return nil
		}
	}
	for _, msg := range req.Messages {
		for _, part := range msg.Parts {
			if part.Result != nil && slices.ContainsFunc(part.Result.Content, func(p ir.Part) bool { return p.Kind == ir.PartToolReference }) {
				return nil
			}
		}
	}
	var losses []ir.Loss
	var tools []ir.Tool
	var toolIdx []int
	for i, tool := range req.Tools {
		origin := coords.origToolIndex(i)
		if slices.ContainsFunc(allowed, func(ref ir.ToolRef) bool { return selectsTool(ref, tool) }) {
			tools = append(tools, tool)
			toolIdx = append(toolIdx, origin)
		} else if origin >= 0 {
			losses = append(losses, ir.Loss{Kind: ir.LossToolNotAllowed, Path: fmt.Sprintf("tools[%d]", origin)})
		}
	}
	req.Tools, coords.toolIdx = tools, toolIdx
	return losses
}

// selectsTool reports whether an allowed_tools reference names tool. Hosted
// references carry the tool type, which may have a dated suffix.
func selectsTool(ref ir.ToolRef, tool ir.Tool) bool {
	if ref.Kind != tool.Kind {
		return false
	}
	switch {
	case tool.Kind == ir.ToolClientSearch:
		return true
	case tool.Hosted != nil:
		return strings.HasPrefix(tool.Hosted.Type, ref.Name) || strings.HasPrefix(ref.Name, tool.Hosted.Type)
	default:
		return ref.Namespace == tool.Namespace && ref.Name == tool.Name
	}
}

// closeFinalModelTurn removes reasoning at the end of a conversation, which an
// interrupted Codex turn leaves behind and no upstream accepts there. When
// needsUserTurn is set and an assistant message is still last, a user message
// asks the model to continue. Turns ending with a hosted tool call are paused
// work of the upstream and stay last.
func closeFinalModelTurn(req *ir.Request, coords *sourceCoords, needsUserTurn bool) []ir.Loss {
	var losses []ir.Loss
	for last := len(req.Messages) - 1; last > 0 && req.Messages[last].Role == ir.RoleAssistant; last-- {
		parts := req.Messages[last].Parts
		keep := len(parts)
		for keep > 0 && parts[keep-1].Kind == ir.PartReasoning {
			keep--
			path := coords.origPartPath(last, keep)
			if path == "" {
				continue
			}
			losses = append(losses, ir.Loss{Kind: ir.LossReasoningTextDropped, Path: path})
			if parts[keep].Reasoning != nil && parts[keep].Reasoning.Token != nil {
				losses = append(losses, ir.Loss{Kind: ir.LossReplayTokenDropped, Path: path})
			}
		}
		if keep > 0 {
			req.Messages[last].Parts = parts[:keep:keep]
			coords.partIdx[last] = coords.partIdx[last][:keep:keep]
			break
		}
		req.Messages = req.Messages[:last:last]
		coords.msgIdx = coords.msgIdx[:last:last]
		coords.partIdx = coords.partIdx[:last:last]
	}
	if !needsUserTurn || !endsWithAnswer(req.Messages) {
		return losses
	}
	req.Messages = append(req.Messages, ir.Message{
		Role:  ir.RoleUser,
		Parts: []ir.Part{{Kind: ir.PartText, Text: continueTurnText}},
	})
	coords.msgIdx = append(coords.msgIdx, -1)
	coords.partIdx = append(coords.partIdx, []int{-1})
	return append(losses, ir.Loss{Kind: ir.LossFinalTurnAdded, Path: "messages", Detail: continueTurnText})
}

// endsWithAnswer reports whether the trailing assistant messages contain text or
// media. Calls without results are removed by the encoders, so they do not count.
func endsWithAnswer(messages []ir.Message) bool {
	answer := false
	for i, last := len(messages)-1, true; i >= 0 && messages[i].Role == ir.RoleAssistant; i-- {
		for _, part := range slices.Backward(messages[i].Parts) {
			if last && (part.Kind == ir.PartOpaque || part.Call != nil && part.Call.Tool.Kind == ir.ToolHosted) {
				return false
			}
			last = false
			answer = answer || part.Kind == ir.PartText || part.Kind == ir.PartRefusal || part.Kind == ir.PartMedia
		}
	}
	return answer
}
