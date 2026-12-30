package anthropic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
)

// collect.go joins a Messages stream into the message object that a buffered
// request expects, for compatible upstreams that stream regardless of
// stream=false. It edits raw objects rather than decoding a typed message, so
// signatures, citations and vendor fields reach the client as sent.

// ErrIncompleteMessageStream reports a stream that ended before its message was
// complete. Such output must not be presented as a finished reply.
var ErrIncompleteMessageStream = errors.New("message stream ended before completion")

// MessageCollector folds Messages stream events in arrival order. The zero
// value is ready for one stream. It is not safe for concurrent use.
type MessageCollector struct {
	message map[string]any         // message_start payload with later updates
	blocks  []map[string]any       // content blocks by stream index
	inputs  map[int]*bytes.Buffer  // partial tool input by block index
	texts   map[int]messageStrings // text members being joined by block index
	stopped bool                   // message_stop or a stop reason was seen
}

// messageStrings holds the text members of one block while deltas arrive.
type messageStrings map[string]*strings.Builder

// Add folds one event payload. Unknown events and pings have no effect.
func (c *MessageCollector) Add(payload []byte) error {
	var event struct {
		Type         string         `json:"type"`          // stream event name
		Index        int            `json:"index"`         // content block position
		Message      map[string]any `json:"message"`       // message_start skeleton
		ContentBlock map[string]any `json:"content_block"` // block skeleton
		Delta        map[string]any `json:"delta"`         // block or message changes
		Usage        map[string]any `json:"usage"`         // cumulative counters
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&event); err != nil {
		return err
	}
	switch event.Type {
	case "message_start":
		c.message = event.Message
	case "content_block_start":
		if event.Index != len(c.blocks) || event.ContentBlock == nil {
			return fmt.Errorf("unexpected content block %d", event.Index)
		}
		c.blocks = append(c.blocks, event.ContentBlock)
	case "content_block_delta":
		if event.Index < 0 || event.Index >= len(c.blocks) {
			return fmt.Errorf("delta for unknown content block %d", event.Index)
		}
		c.addDelta(event.Index, event.Delta)
	case "message_delta":
		if c.message == nil {
			return ErrIncompleteMessageStream
		}
		maps.Copy(c.message, event.Delta)
		usage, _ := c.message["usage"].(map[string]any)
		if usage == nil {
			usage = map[string]any{}
		}
		for key, value := range event.Usage {
			if value != nil {
				usage[key] = value
			}
		}
		c.message["usage"] = usage
		reason, _ := event.Delta["stop_reason"].(string)
		c.stopped = c.stopped || reason != ""
	case "message_stop":
		c.stopped = true
	}
	return nil
}

// addDelta joins one block delta. Each delta type extends one block member.
func (c *MessageCollector) addDelta(index int, delta map[string]any) {
	appendText := func(member string) {
		text, _ := delta[member].(string)
		if c.texts == nil {
			c.texts = map[int]messageStrings{}
		}
		if c.texts[index] == nil {
			c.texts[index] = messageStrings{}
		}
		joined := c.texts[index][member]
		if joined == nil {
			joined = &strings.Builder{}
			initial, _ := c.blocks[index][member].(string)
			_, _ = joined.WriteString(initial)
			c.texts[index][member] = joined
		}
		_, _ = joined.WriteString(text)
	}
	switch delta["type"] {
	case "text_delta":
		appendText("text")
	case "thinking_delta":
		appendText("thinking")
	case "signature_delta":
		appendText("signature")
	case "input_json_delta":
		if c.inputs == nil {
			c.inputs = map[int]*bytes.Buffer{}
		}
		if c.inputs[index] == nil {
			c.inputs[index] = &bytes.Buffer{}
		}
		fragment, _ := delta["partial_json"].(string)
		_, _ = c.inputs[index].WriteString(fragment)
	case "citations_delta":
		citations, _ := c.blocks[index]["citations"].([]any)
		c.blocks[index]["citations"] = append(citations, delta["citation"])
	}
}

// Message returns the finished message JSON. It fails when the stream lacked its
// start or end, or when a tool input never became valid JSON.
func (c *MessageCollector) Message() ([]byte, error) {
	if c.message == nil || !c.stopped {
		return nil, ErrIncompleteMessageStream
	}
	content := make([]any, len(c.blocks))
	for index, block := range c.blocks {
		for member, joined := range c.texts[index] {
			block[member] = joined.String()
		}
		if input := c.inputs[index]; input != nil && len(bytes.TrimSpace(input.Bytes())) > 0 {
			if !json.Valid(input.Bytes()) {
				return nil, fmt.Errorf("%w: tool input of block %d", ErrIncompleteMessageStream, index)
			}
			block["input"] = json.RawMessage(input.Bytes())
		}
		content[index] = block
	}
	c.message["content"] = content
	return json.Marshal(c.message)
}
