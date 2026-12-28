package convert

import (
	"fmt"
	"slices"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// late_system.go keeps instructions added during a conversation where the
// client put them. Anthropic caches prompts in the order tools, system and
// messages, so moving a later system message into the top-level system changes
// the start of the prompt and makes the whole history miss the cache.

// keepLateSystemMessages turns system and developer messages that follow the
// first assistant message into user messages wrapped in a system-reminder tag.
// Earlier ones remain for the encoder, which moves them to the top-level system.
// Parts keep their positions, so loss paths and cache marks stay valid.
func keepLateSystemMessages(req *ir.Request, coords *sourceCoords) []ir.Loss {
	first := slices.IndexFunc(req.Messages, func(m ir.Message) bool { return m.Role == ir.RoleAssistant })
	if first < 0 {
		return nil
	}
	var losses []ir.Loss
	for i := first + 1; i < len(req.Messages); i++ {
		msg := req.Messages[i]
		if msg.Role != ir.RoleSystem && msg.Role != ir.RoleDeveloper {
			continue
		}
		start, end := -1, -1
		for j, p := range msg.Parts {
			if p.Kind == ir.PartText && p.Text != "" {
				if start < 0 {
					start = j
				}
				end = j
			}
		}
		if start < 0 {
			continue
		}
		msg.Role = ir.RoleUser
		msg.Parts = slices.Clone(msg.Parts)
		msg.Parts[start].Text = "<system-reminder>\n" + msg.Parts[start].Text
		msg.Parts[end].Text += "\n</system-reminder>"
		if losses == nil {
			req.Messages = slices.Clone(req.Messages)
		}
		req.Messages[i] = msg
		source := i
		if coords != nil && i < len(coords.msgIdx) {
			source = coords.msgIdx[i]
		}
		losses = append(losses, ir.Loss{
			Kind: ir.LossSystemRelocated, Path: fmt.Sprintf("messages[%d]", source), Detail: "user_reminder",
		})
	}
	return losses
}
