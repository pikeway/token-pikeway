package convert

import (
	"encoding/json"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// agent_message.go carries the messages Codex agents send each other to
// upstreams without such an item. A sub-agent receives its task only as an
// agent_message input item, so dropping the item as opaque left it with no task.

// lowerResponsesItems turns the Responses-only input items that carry
// conversation content into user messages in place, splitting the assistant turn
// that held the opaque item. read returns the text of an item and whether it is
// replaced; an item replaced by empty text is removed.
func lowerResponsesItems(req *ir.Request, read func(item *ir.OpaqueItem) (text string, replace bool)) {
	var out []ir.Message
	for i, msg := range req.Messages {
		start := 0
		for j, part := range msg.Parts {
			if part.Kind != ir.PartOpaque || part.Opaque == nil || part.Opaque.Origin != protocol.ProtocolOpenAIResponses {
				continue
			}
			text, replace := read(part.Opaque)
			if !replace {
				continue
			}
			if out == nil {
				out = append(make([]ir.Message, 0, len(req.Messages)+2), req.Messages[:i]...)
			}
			if j > start {
				before := msg
				before.Parts = msg.Parts[start:j:j]
				out = append(out, before)
			}
			start = j + 1
			if text != "" {
				out = append(out, userTextMessage(text))
			}
		}
		if out != nil && (start < len(msg.Parts) || start == 0) {
			rest := msg
			rest.Parts = msg.Parts[start:]
			out = append(out, rest)
		}
	}
	if out != nil {
		req.Messages = out
	}
}

// userTextMessage returns a user message with one text part.
func userTextMessage(text string) ir.Message {
	return ir.Message{Role: ir.RoleUser, Parts: []ir.Part{{Kind: ir.PartText, Text: text}}}
}

// agentMessageText joins the text of an agent_message item. It is taken from
// input_text and encrypted_content parts; for custom providers Codex puts the
// plain task text in the latter.
func agentMessageText(raw []byte) string {
	var item struct {
		Content json.RawMessage `json:"content"` // string or content parts
	}
	if json.Unmarshal(raw, &item) != nil {
		return ""
	}
	var text string
	if json.Unmarshal(item.Content, &text) == nil {
		return text
	}
	var parts []struct {
		Type      string `json:"type"`              // content part type
		Text      string `json:"text"`              // envelope text
		Encrypted string `json:"encrypted_content"` // task body
	}
	if json.Unmarshal(item.Content, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, part := range parts {
		switch part.Type {
		case "input_text", "text":
			b.WriteString(part.Text)
		case "encrypted_content":
			b.WriteString(part.Encrypted)
		}
	}
	return b.String()
}
