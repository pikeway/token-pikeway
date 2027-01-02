package pikewaycalls

import (
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// native.go restores written calls in replies that reach the client in the
// upstream's own protocol. Events that need no change keep their bytes.
//
// Only a reply that ended normally and made no call itself is changed: a reply cut
// by the token limit can hold half a command, and a call that the model also made
// must not run twice.

// maxHeld bounds the held text. Longer text is delivered as it came.
const maxHeld = 4 << 20

// Native rewrites one reply. Calls must not overlap.
type Native interface {
	// Event returns the events to deliver in place of one stream event.
	Event(body []byte) [][]byte
	// Flush returns what is still held back at the end of the stream.
	Flush() [][]byte
	// Reply returns a complete reply with its written calls restored.
	Reply(body []byte) []byte
}

// written is the text of the open part and the call found in it.
type written struct {
	offered map[string]bool
	newID   func(prefix string) string
	find    Finder
	holding bool
	held    strings.Builder
	native  bool // the reply made a call itself
}

// chat rewrites a Chat Completions reply.
type chat struct {
	written
	last []byte // newest chunk, the pattern for added ones
}

// messages rewrites an Anthropic Messages reply.
type messages struct {
	written
	index   int64  // index of the open text block
	open    bool   // a text block is being read
	start   []byte // its start until some of its text is delivered
	stop    []byte // its stop behind held text
	dropped int64  // blocks that were left out; later blocks move up
}

// NewMessages rewrites Anthropic Messages replies, NewChat Chat Completions replies.
// Both return nil when the request offers no function.
func NewMessages(request []byte, newID func(prefix string) string) Native {
	offered := map[string]bool{}
	gjson.GetBytes(request, "tools").ForEach(func(_, tool gjson.Result) bool {
		if kind := tool.Get("type").String(); kind == "" || kind == "custom" { // others run at the vendor
			offered[tool.Get("name").String()] = true
		}
		return true
	})
	if delete(offered, ""); len(offered) == 0 || gjson.GetBytes(request, "tool_choice.type").String() == "none" {
		return nil
	}
	return &messages{written: written{offered: offered, newID: newID}}
}

// NewChat is described at NewMessages.
func NewChat(request []byte, newID func(prefix string) string) Native {
	offered := map[string]bool{}
	gjson.GetBytes(request, "tools").ForEach(func(_, tool gjson.Result) bool {
		offered[tool.Get("function.name").String()] = true
		return true
	})
	if delete(offered, ""); len(offered) == 0 || gjson.GetBytes(request, "tool_choice").String() == "none" {
		return nil
	}
	return &chat{written: written{offered: offered, newID: newID}}
}

// add takes the next text and returns what can be delivered now.
func (w *written) add(text string) string {
	if w.holding {
		_, _ = w.held.WriteString(text)
		if w.held.Len() > maxHeld {
			return w.rest()
		}
		return ""
	}
	text, call := w.find.Next(text)
	if call != "" {
		w.holding = true
		_, _ = w.held.WriteString(call)
	}
	return text
}

// rest returns the held text and stops holding it.
func (w *written) rest() string {
	text := w.find.Rest() + w.held.String()
	w.drop()
	return text
}

// drop forgets the held text.
func (w *written) drop() {
	w.find, w.holding = Finder{fence: w.find.fence}, false
	w.held.Reset()
}

// calls returns the held calls when the reply ended normally without a call.
func (w *written) calls(ended bool) ([]Call, bool) {
	if !w.holding || w.native || !ended {
		return nil, false
	}
	return Parse(w.held.String(), w.offered)
}

// Event implements Native.
func (c *chat) Event(body []byte) [][]byte {
	event := gjson.ParseBytes(body)
	choices := event.Get("choices")
	if !choices.IsArray() || choices.Get("#").Int() != 1 {
		return [][]byte{body}
	}
	c.last = append(c.last[:0], body...)
	var out [][]byte
	delta := choices.Get("0.delta")
	if call := delta.Get("tool_calls.0"); call.Exists() {
		if c.holding && Repeats(c.held.String(), call.Get("function.name").String()) {
			c.drop()
		}
		out = append(out, c.Flush()...)
		c.native = true
	}
	finish := choices.Get("0.finish_reason").String()
	if content := delta.Get("content"); content.Type == gjson.String && content.Str != "" {
		text := c.add(content.Str)
		switch {
		case text == content.Str:
		case text != "":
			body = set(body, "choices.0.delta.content", text)
		case delta.Get("@keys.#").Int() == 1 && finish == "" && !event.Get("usage").IsObject():
			return out // nothing else is in the chunk
		default:
			body, _ = sjson.DeleteBytes(body, "choices.0.delta.content")
		}
	}
	if finish == "" {
		return append(out, body)
	}
	if calls, ok := c.calls(finish == "stop" || finish == "tool_calls"); ok {
		c.drop()
		if len(calls) > 0 {
			out = append(out, c.chunk("tool_calls", c.toolCalls(calls, true)))
			body = set(body, "choices.0.finish_reason", "tool_calls")
		}
		return append(out, body)
	}
	return append(append(out, c.Flush()...), body)
}

// Flush implements Native.
func (c *chat) Flush() [][]byte {
	if text := c.rest(); text != "" {
		return [][]byte{c.chunk("content", text)}
	}
	return nil
}

// chunk writes a chunk like the newest one with a single delta field.
func (c *chat) chunk(field string, value any) []byte {
	body := []byte(`{"object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":null}]}`)
	for _, key := range []string{"model", "created", "id"} {
		if old := gjson.GetBytes(c.last, key); old.Exists() {
			body, _ = sjson.SetRawBytes(body, key, []byte(old.Raw))
		}
	}
	return set(body, "choices.0.delta."+field, value)
}

// toolCalls writes calls in the Chat format.
func (c *chat) toolCalls(calls []Call, indexed bool) []map[string]any {
	out := make([]map[string]any, len(calls))
	for i, call := range calls {
		out[i] = map[string]any{"id": c.newID("call_"), "type": "function", "function": map[string]any{"name": call.Name, "arguments": call.Arguments}}
		if indexed {
			out[i]["index"] = i
		}
	}
	return out
}

// Reply implements Native.
func (c *chat) Reply(body []byte) []byte {
	reply := gjson.ParseBytes(body)
	message, finish := reply.Get("choices.0.message"), reply.Get("choices.0.finish_reason").String()
	if reply.Get("choices.#").Int() != 1 || message.Get("tool_calls.0").Exists() {
		return body
	}
	text := c.add(message.Get("content").String())
	calls, ok := c.calls(finish == "stop" || finish == "tool_calls")
	if !ok || len(calls) == 0 {
		return body
	}
	var content any
	if text != "" {
		content = text
	}
	body = set(body, "choices.0.message.content", content)
	body = set(body, "choices.0.message.tool_calls", c.toolCalls(calls, false))
	return set(body, "choices.0.finish_reason", "tool_calls")
}

// Event implements Native.
func (m *messages) Event(body []byte) [][]byte {
	event := gjson.ParseBytes(body)
	index := event.Get("index").Int()
	switch kind := event.Get("type").String(); kind {
	case "content_block_start":
		block := event.Get("content_block")
		call := strings.HasSuffix(block.Get("type").String(), "tool_use")
		var out [][]byte
		if m.holding && call && Repeats(m.held.String(), block.Get("name").String()) {
			out = m.cut()
		} else {
			out = m.Flush()
		}
		m.native = m.native || call
		if block.Get("type").String() == "text" && block.Get("text").String() == "" {
			m.open, m.index, m.start = true, index, append([]byte(nil), body...)
			m.find = Finder{}
			return out
		}
		return append(out, m.moved(body, index))
	case "content_block_delta":
		if !m.open || index != m.index {
			return [][]byte{m.moved(body, index)}
		}
		delta := event.Get("delta")
		said := delta.Get("text").String()
		if delta.Get("type").String() != "text_delta" {
			return append(m.begin(), m.moved(body, index))
		}
		if said == "" { // a heartbeat of the gateway
			if m.start != nil {
				return [][]byte{[]byte(`{"type":"ping"}`)}
			}
			return [][]byte{m.moved(body, index)}
		}
		text := m.add(said)
		switch text {
		case "":
			return nil
		case said:
			return append(m.begin(), m.moved(body, index))
		}
		return append(m.begin(), m.text(text))
	case "content_block_stop":
		if !m.open || index != m.index {
			return [][]byte{m.moved(body, index)}
		}
		m.stop = append([]byte(nil), body...)
		if m.holding {
			return nil
		}
		return m.Flush()
	case "message_delta":
		reason := event.Get("delta.stop_reason").String()
		// Calls that Anthropic reviewed by their IDs cannot be added to.
		ended := (reason == "end_turn" || reason == "tool_use") && !event.Get("delta.safeguard_results").Exists()
		calls, ok := m.calls(ended)
		if !ok {
			return append(m.Flush(), body)
		}
		out := m.cut()
		for i, call := range calls {
			out = append(out, m.block(m.index-m.dropped+1+int64(i), call)...)
		}
		if len(calls) > 0 {
			body = set(body, "delta.stop_reason", "tool_use")
		}
		return append(out, body)
	case "message_stop", "error":
		return append(m.Flush(), body)
	}
	return [][]byte{body}
}

// Flush implements Native.
func (m *messages) Flush() [][]byte {
	if !m.open {
		return nil
	}
	out := m.begin()
	if text := m.rest(); text != "" {
		out = append(out, m.text(text))
	}
	return m.finish(out)
}

// cut ends the open block before the held text, which is left out. A block without
// any other text disappears.
func (m *messages) cut() [][]byte {
	m.drop()
	if m.start != nil {
		m.start, m.stop, m.open = nil, nil, false
		m.dropped++
		return nil
	}
	return m.finish(nil)
}

// finish delivers the stop of the open block when it has arrived.
func (m *messages) finish(out [][]byte) [][]byte {
	if m.stop != nil {
		out = append(out, m.moved(m.stop, m.index))
		m.stop, m.open = nil, false
	}
	return out
}

// begin delivers the start of the open block once.
func (m *messages) begin() [][]byte {
	if m.start == nil {
		return nil
	}
	start := m.moved(m.start, m.index)
	m.start = nil
	return [][]byte{start}
}

// moved writes the index that the client sees.
func (m *messages) moved(body []byte, index int64) []byte {
	if m.dropped == 0 {
		return body
	}
	return set(body, "index", index-m.dropped)
}

// text writes a delta of the open block.
func (m *messages) text(text string) []byte {
	return set([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":""}}`), "delta.text", text, "index", m.index-m.dropped)
}

// block writes the events of one call.
func (m *messages) block(index int64, call Call) [][]byte {
	return [][]byte{
		set([]byte(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"","name":"","input":{}}}`), "index", index, "content_block.id", m.newID("toolu_"), "content_block.name", call.Name),
		set([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":""}}`), "index", index, "delta.partial_json", call.Arguments),
		set([]byte(`{"type":"content_block_stop","index":0}`), "index", index),
	}
}

// Reply implements Native.
func (m *messages) Reply(body []byte) []byte {
	reply := gjson.ParseBytes(body)
	blocks := reply.Get("content").Array()
	reason := reply.Get("stop_reason").String()
	if len(blocks) == 0 || blocks[len(blocks)-1].Get("type").String() != "text" || reply.Get("safeguard_results").Exists() {
		return body
	}
	for _, block := range blocks {
		m.native = m.native || strings.HasSuffix(block.Get("type").String(), "tool_use")
	}
	text := m.add(blocks[len(blocks)-1].Get("text").String())
	calls, ok := m.calls(reason == "end_turn" || reason == "tool_use")
	if !ok || len(calls) == 0 {
		return body
	}
	kept := make([]string, 0, len(blocks)+len(calls))
	for _, block := range blocks[:len(blocks)-1] {
		kept = append(kept, block.Raw)
	}
	if text != "" {
		kept = append(kept, string(set([]byte(blocks[len(blocks)-1].Raw), "text", text)))
	}
	for _, call := range calls {
		block := set([]byte(`{"type":"tool_use","id":"","name":"","input":{}}`), "id", m.newID("toolu_"), "name", call.Name)
		block, _ = sjson.SetRawBytes(block, "input", []byte(call.Arguments))
		kept = append(kept, string(block))
	}
	body, _ = sjson.SetRawBytes(body, "content", []byte("["+strings.Join(kept, ",")+"]"))
	return set(body, "stop_reason", "tool_use")
}

// set writes values into a JSON object at fixed paths, which cannot fail.
func set(body []byte, pathsAndValues ...any) []byte {
	for i := 0; i+1 < len(pathsAndValues); i += 2 {
		path, _ := pathsAndValues[i].(string)
		body, _ = sjson.SetBytes(body, path, pathsAndValues[i+1])
	}
	return body
}
