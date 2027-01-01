package convert

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/chat"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/messages"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// message_tools.go applies tool changes that clients make inside the conversation
// to the request's tools, for upstreams that know only one list per request.

// toolChange is a tool_addition or tool_removal block of a Messages client.
type toolChange struct {
	Type string `json:"type"` // "tool_addition" or "tool_removal"
	Tool struct {
		Type       string          `json:"type"`       // "tool_definition" or a reference type
		Name       string          `json:"name"`       // referenced tool
		Definition json.RawMessage `json:"definition"` // declaration of the added tool
	} `json:"tool"`
}

// mergeMessageTools moves tool changes inside system messages into the request's
// tools. A route to the client's own protocol keeps them in place.
func mergeMessageTools(req *ir.Request, coords *sourceCoords, route Route) error {
	if route.Client == route.Upstream {
		return nil
	}
	switch route.Client {
	case protocol.ProtocolOpenAIChatCompletions:
		return mergeChatMessageTools(req, coords)
	case protocol.ProtocolAnthropicMessages:
		return mergeToolChanges(req, coords)
	default:
		return nil
	}
}

// mergeToolChanges applies the tool_addition and tool_removal blocks of a Messages
// client in order, so that the tools match the end of the conversation.
func mergeToolChanges(req *ir.Request, coords *sourceCoords) error {
	declared := slices.Clone(req.Tools)
	for i := 0; i < len(req.Messages); i++ {
		msg := &req.Messages[i]
		if msg.Role != ir.RoleSystem {
			continue
		}
		count := len(msg.Parts)
		for p := 0; p < len(msg.Parts); p++ {
			opaque := msg.Parts[p].Opaque
			if opaque == nil || (opaque.Type != "tool_addition" && opaque.Type != "tool_removal") {
				continue
			}
			var change toolChange
			if err := json.Unmarshal(opaque.Raw, &change); err != nil {
				return fmt.Errorf("messages[%d].content[%d]: %w", i, p, err)
			}
			switch {
			case change.Type == "tool_removal" && change.Tool.Type == "tool_reference":
				if at := slices.IndexFunc(req.Tools, func(t ir.Tool) bool { return t.Name == change.Tool.Name }); at >= 0 {
					req.Tools = slices.Delete(req.Tools, at, at+1)
					coords.toolIdx = slices.Delete(coords.toolIdx, at, at+1)
				}
			case change.Type == "tool_addition" && change.Tool.Type == "tool_definition":
				tools, err := messages.DecodeTools(slices.Concat([]byte("["), change.Tool.Definition, []byte("]")))
				if err != nil {
					return fmt.Errorf("messages[%d].content[%d]: %w", i, p, err)
				}
				declared = append(declared, tools...)
				addMessageTools(req, coords, tools)
			case change.Type == "tool_addition" && change.Tool.Type == "tool_reference":
				for _, tool := range slices.Backward(declared) {
					if tool.Name == change.Tool.Name {
						// The reference makes a deferred tool available.
						tool.DeferLoading = nil
						addMessageTools(req, coords, []ir.Tool{tool})
						break
					}
				}
			default:
				// MCP servers are connected by Anthropic and have no counterpart.
				continue
			}
			msg.Parts = slices.Delete(msg.Parts, p, p+1)
			coords.partIdx[i] = slices.Delete(coords.partIdx[i], p, p+1)
			p--
		}
		if count > 0 && len(msg.Parts) == 0 {
			deleteMessage(req, coords, i)
			i--
		}
	}
	return nil
}

// addMessageTools adds tools to the request. A later declaration replaces an
// earlier tool of the same name.
func addMessageTools(req *ir.Request, coords *sourceCoords, tools []ir.Tool) {
	for _, tool := range tools {
		same := slices.IndexFunc(req.Tools, func(t ir.Tool) bool { return t.Kind == tool.Kind && t.Name == tool.Name })
		if same >= 0 {
			req.Tools[same] = tool
			continue
		}
		req.Tools = append(req.Tools, tool)
		coords.toolIdx = append(coords.toolIdx, -1)
	}
}

// deleteMessage removes message i and its source coordinates.
func deleteMessage(req *ir.Request, coords *sourceCoords, i int) {
	req.Messages = slices.Delete(req.Messages, i, i+1)
	coords.msgIdx = slices.Delete(coords.msgIdx, i, i+1)
	coords.partIdx = slices.Delete(coords.partIdx, i, i+1)
}

// mergeChatMessageTools moves tools that a Chat client declared inside a system
// message into the request's tools. Kimi clients add tools during a conversation
// this way.
func mergeChatMessageTools(req *ir.Request, coords *sourceCoords) error {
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
		addMessageTools(req, coords, tools)
		if len(msg.Parts) == 0 {
			deleteMessage(req, coords, i)
			i--
		}
	}
	return nil
}
