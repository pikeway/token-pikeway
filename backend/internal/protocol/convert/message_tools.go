package convert

import (
	"fmt"
	"slices"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/chat"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// mergeMessageTools moves tools that a Chat client declared inside a system
// message into the request's tools. Kimi clients add tools during a conversation
// this way; Responses and Messages know only one list per request. A later
// declaration replaces an earlier tool of the same name. Chat targets keep the
// declarations in place.
func mergeMessageTools(req *ir.Request, coords *sourceCoords, route Route) error {
	if route.Client != protocol.ProtocolOpenAIChatCompletions || route.Upstream == protocol.ProtocolOpenAIChatCompletions {
		return nil
	}
	for i := 0; i < len(req.Messages); i++ {
		msg := &req.Messages[i]
		if msg.Role != ir.RoleSystem {
			continue
		}
		raw, ok := msg.Extra.Take("tools")
		if !ok {
			continue
		}
		tools, err := chat.DecodeTools(raw)
		if err != nil {
			return fmt.Errorf("messages[%d].%w", i, err)
		}
		for _, tool := range tools {
			same := slices.IndexFunc(req.Tools, func(t ir.Tool) bool { return t.Kind == tool.Kind && t.Name == tool.Name })
			if same >= 0 {
				req.Tools[same] = tool
				continue
			}
			req.Tools = append(req.Tools, tool)
			coords.toolIdx = append(coords.toolIdx, -1)
		}
		if len(msg.Parts) == 0 {
			req.Messages = slices.Delete(req.Messages, i, i+1)
			coords.msgIdx = slices.Delete(coords.msgIdx, i, i+1)
			coords.partIdx = slices.Delete(coords.partIdx, i, i+1)
			i--
		}
	}
	return nil
}
