package session

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// history_delivery.go finds the stored identifiers in an answer that is about to
// reach the client. Their ownership is recorded before the client reads them, so
// a follow-up request sent at once is already allowed. Only what the client was
// given counts; identifiers that merely appear in its requests prove nothing.

// maxObservedEventBytes bounds one buffered event. A larger one, usually an
// image, passes through and its identifiers are not recorded.
const maxObservedEventBytes = 8 << 20

// HistoryScanner splits an HTTP answer into JSON events and reports the
// identifiers found in each. It accepts Server-Sent Events and a plain JSON body.
type HistoryScanner struct {
	extract func(event []byte) []string // identifiers in one event
	report  func(ids []string)          // receives each nonempty result
	pending []byte                      // unfinished line or JSON body
	plain   bool                        // the answer is one JSON object
	started bool                        // plain has been decided
	skip    bool                        // the current line exceeded the limit
}

// NewHistoryScanner returns a scanner that passes identifiers found by extract
// to report.
func NewHistoryScanner(extract func(event []byte) []string, report func(ids []string)) *HistoryScanner {
	return &HistoryScanner{extract: extract, report: report}
}

// Write inspects the next bytes of the answer without retaining data.
func (s *HistoryScanner) Write(data []byte) {
	if !s.started {
		first := bytes.TrimLeft(data, " \t\r\n")
		if len(first) == 0 {
			return
		}
		s.started, s.plain = true, first[0] == '{'
	}
	if s.plain {
		s.writePlain(data)
		return
	}
	for len(data) > 0 {
		line, rest, complete := bytes.Cut(data, []byte{'\n'})
		data = rest
		if complete && len(s.pending) == 0 && !s.skip {
			s.line(line)
			continue
		}
		s.keep(line)
		if complete {
			s.line(s.pending)
			s.pending, s.skip = s.pending[:0], false
		}
	}
}

// writePlain waits for the whole object, which most handlers write at once.
func (s *HistoryScanner) writePlain(data []byte) {
	event := data
	if len(s.pending) > 0 || s.skip {
		s.keep(data)
		event = s.pending
	}
	if s.skip {
		return
	}
	if bytes.HasSuffix(bytes.TrimRight(data, " \t\r\n"), []byte{'}'}) && gjson.ValidBytes(event) {
		s.event(event)
		s.pending = nil
		return
	}
	if len(s.pending) == 0 {
		s.keep(data)
	}
}

func (s *HistoryScanner) keep(data []byte) {
	if s.skip || len(s.pending)+len(data) > maxObservedEventBytes {
		s.pending, s.skip = nil, true
		return
	}
	s.pending = append(s.pending, data...)
}

func (s *HistoryScanner) line(line []byte) {
	if data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:")); ok {
		s.event(data)
	}
}

func (s *HistoryScanner) event(event []byte) {
	if ids := s.extract(event); len(ids) > 0 {
		s.report(ids)
	}
}

// DeliveredItemIDs returns the identifiers that later Responses requests can use
// to name the output items in event, a stream event or a complete response. A
// compaction repeats items of its own request and therefore yields none.
func DeliveredItemIDs(event []byte) []string {
	if !bytes.Contains(event, []byte(`"output`)) && !bytes.Contains(event, []byte(`response.output_item.done`)) {
		return nil
	}
	root := wirejson.ParseView(event)
	var items gjson.Result
	switch root.Get("type").String() {
	case "response.output_item.done":
		return itemIDs(nil, root.Get("item"))
	case "response.completed", "response.incomplete", "response.failed":
		items = root.Get("response.output")
	case "":
		if root.Get("object").String() == "response" {
			items = root.Get("output")
		}
	}
	var ids []string
	if items.IsArray() {
		items.ForEach(func(_, item gjson.Result) bool {
			ids = itemIDs(ids, item)
			return true
		})
	}
	return ids
}

// DeliveredMessageID returns the ID of the message in event, a Messages stream
// event or a complete message. A thread continuation names it.
func DeliveredMessageID(event []byte) []string {
	if !bytes.Contains(event, []byte(`"message`)) {
		return nil
	}
	root := wirejson.ParseView(event)
	id := ""
	switch root.Get("type").String() {
	case "message_start":
		id = root.Get("message.id").String()
	case "message":
		id = root.Get("id").String()
	}
	if id = strings.TrimSpace(id); id == "" {
		return nil
	}
	return []string{strings.Clone(id)}
}

// itemIDs appends the item ID and, for a tool call, its call ID, because clients
// use either one in an item reference.
func itemIDs(ids []string, item gjson.Result) []string {
	for _, field := range []string{"id", "call_id"} {
		if id := strings.TrimSpace(item.Get(field).String()); id != "" {
			ids = append(ids, strings.Clone(id))
		}
	}
	return ids
}
