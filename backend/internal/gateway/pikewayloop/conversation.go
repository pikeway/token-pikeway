package pikewayloop

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// conversation.go rebuilds the newest items of a Responses WebSocket. A client
// that continues the previous response sends only the new tool results; the calls
// they answer were in the reply.

// maxKept bounds the kept items of one connection in bytes. A longer tail is
// forgotten, and the count of equal turns starts again.
const maxKept = 2 << 20

// Conversation keeps the newest items of one connection. Calls must not overlap.
type Conversation struct {
	items []string // raw Responses input items, oldest first
	size  int
}

// Request adds the input of a response.create frame and reports a loop that it ends in.
func (c *Conversation) Request(frame []byte) (Loop, bool) {
	if gjson.GetBytes(frame, "previous_response_id").String() == "" {
		c.items, c.size = nil, 0
	}
	input := gjson.GetBytes(frame, "input")
	if !input.IsArray() {
		c.items, c.size = nil, 0
		return Loop{}, false
	}
	for _, item := range newest(input) {
		c.keep(item.Raw)
	}
	items := make([]gjson.Result, len(c.items))
	for i, raw := range c.items {
		items[i] = gjson.Parse(raw)
	}
	return findLoop(protocol.ProtocolOpenAIResponses, items)
}

// Event adds a tool call that the upstream completed.
func (c *Conversation) Event(frame []byte) {
	if !bytes.Contains(frame, []byte(`"response.output_item.done"`)) || gjson.GetBytes(frame, "type").String() != "response.output_item.done" {
		return
	}
	if item := gjson.GetBytes(frame, "item"); readResponses(item).kind != 0 {
		c.keep(item.Raw)
	}
}

// keep appends one item and drops old ones.
func (c *Conversation) keep(raw string) {
	c.items, c.size = append(c.items, strings.Clone(raw)), c.size+len(raw)
	for len(c.items) > maxItems || c.size > maxKept {
		c.size -= len(c.items[0])
		c.items[0], c.items = "", c.items[1:]
	}
}
