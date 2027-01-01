package convert

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// reasoning_parts.go keeps reasoning summary parts of a Responses upstream
// readable in protocols that have one reasoning text instead of a list of parts.

// reasoningJoiner puts a blank line where reasoning text moves to another
// summary part, unless there is whitespace on either side. Chat has one
// reasoning_content for the whole answer, so there a new reasoning item counts too.
type reasoningJoiner struct {
	off       bool            // route needs no separators
	wholeText bool            // client joins the reasoning of all items
	open      bool            // a reasoning item is being streamed
	segment   int             // summary part of the last text
	moved     bool            // a new item started since the last text
	last      rune            // last delivered rune, zero before the first text
	upstream  strings.Builder // text of the open item as sent by the upstream
	client    strings.Builder // text of the open item with separators
}

// newReasoningJoiner configures separators for route.
func newReasoningJoiner(route Route) *reasoningJoiner {
	return &reasoningJoiner{
		off:       route.Upstream != protocol.ProtocolOpenAIResponses || route.Client == protocol.ProtocolOpenAIResponses,
		wholeText: route.Client == protocol.ProtocolOpenAIChatCompletions,
	}
}

// startItem prepares j for the text of the next reasoning item.
func (j *reasoningJoiner) startItem() {
	j.upstream.Reset()
	j.client.Reset()
	j.segment, j.moved = 0, true
	if !j.wholeText {
		j.last = 0
	}
}

// add returns text of the given summary part with the separator due before it.
func (j *reasoningJoiner) add(segment int, text string) string {
	if text == "" {
		return ""
	}
	_, _ = j.upstream.WriteString(text)
	first, _ := utf8.DecodeRuneInString(text)
	if j.last != 0 && (j.moved || segment != j.segment) && !unicode.IsSpace(j.last) && !unicode.IsSpace(first) {
		text = "\n\n" + text
	}
	j.segment, j.moved = segment, false
	j.last, _ = utf8.DecodeLastRuneInString(text)
	_, _ = j.client.WriteString(text)
	return text
}

// finish returns the segments of a complete item. Text that was already
// streamed stays exactly as the client received it.
func (j *reasoningJoiner) finish(segments []string) []string {
	if streamed := j.upstream.String(); streamed != "" {
		if strings.Join(segments, "") == streamed {
			return []string{j.client.String()}
		}
		return segments
	}
	out := slices.Clone(segments)
	for i, segment := range segments {
		out[i] = j.add(i, segment)
	}
	return out
}

// events applies the separators to decoded stream events.
func (j *reasoningJoiner) events(events []ir.Event) []ir.Event {
	if j.off {
		return events
	}
	for i := range events {
		ev := &events[i]
		switch ev.Kind {
		case ir.EventPartStart:
			if j.open = ev.Part != nil && ev.Part.Kind == ir.PartReasoning; j.open {
				j.startItem()
			}
		case ir.EventPartDelta:
			if j.open && ev.Delta != nil && ev.Delta.Opaque == nil {
				ev.Delta = ev.Delta.Clone()
				ev.Delta.Text = j.add(ev.Delta.Segment, ev.Delta.Text)
			}
		case ir.EventPartEnd:
			if j.open && ev.Part != nil && ev.Part.Reasoning != nil {
				ev.Part.Reasoning.Segments = j.finish(ev.Part.Reasoning.Segments)
			}
			j.open = false
		}
	}
	return events
}

// response applies the separators to a buffered response.
func (j *reasoningJoiner) response(resp *ir.Response) {
	if j.off {
		return
	}
	for i := range resp.Parts {
		if r := resp.Parts[i].Reasoning; resp.Parts[i].Kind == ir.PartReasoning && r != nil {
			j.startItem()
			r.Segments = j.finish(r.Segments)
		}
	}
}
