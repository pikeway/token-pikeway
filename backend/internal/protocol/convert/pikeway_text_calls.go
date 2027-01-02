package convert

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/pikewaycalls"
)

// pikeway_text_calls.go restores tool calls that the model wrote into its text on
// converted routes. Native routes do the same at the client's writer.
//
// Text from the first mark on is held until the reply ends. Only a reply that
// ended normally and made no call itself gets its written calls restored: a reply
// cut by the token limit can hold half a command, and a model that made the call
// as well must not run it twice.

// maxHeldCalls bounds the held text. Longer text is delivered as it came.
const maxHeldCalls = 4 << 20

// textCallStage watches the text parts of one upstream reply. Its parts arrive one
// after another, each with a start, deltas, and an end.
type textCallStage struct {
	offered map[string]bool            // tools as the upstream saw them; nil turns the stage off
	newID   func(prefix string) string // call identifiers
	find    pikewaycalls.Finder
	start   *ir.Event       // start of the open text part until some of its text is delivered
	open    bool            // a text part is being read
	index   int             // upstream index of that part
	sent    strings.Builder // delivered text of that part
	holding bool            // a mark was found
	held    strings.Builder // text from the mark on
	end     *ir.Event       // end of the open part behind the held text
	usage   []ir.Event      // usage reports behind the held text
	native  bool            // the reply made a call itself
	dropped int             // text parts that were left out; later parts move up
}

// pikewayOfferedTools returns the names of the functions an upstream request offers.
func pikewayOfferedTools(req *ir.Request, route Route) map[string]bool {
	switch route.Upstream {
	case protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses:
	default:
		return nil // Gemini models do not write such calls, and Qoder has its own reader
	}
	if req.ToolChoice != nil && req.ToolChoice.Mode == ir.ToolChoiceNone {
		return nil
	}
	var offered map[string]bool
	for _, tool := range req.Tools {
		if tool.Kind == ir.ToolFunction && tool.Name != "" {
			if offered == nil {
				offered = make(map[string]bool, len(req.Tools))
			}
			offered[tool.Name] = true
		}
	}
	return offered
}

// newTextCallStage prepares the stage of one reply.
func newTextCallStage(x *Exchange) *textCallStage {
	stage := &textCallStage{newID: x.runtime.NewID}
	if !x.compaction {
		stage.offered = x.pikewayTools
	}
	return stage
}

// events passes upstream events on and replaces written calls.
func (s *textCallStage) events(in []ir.Event) []ir.Event {
	if s.offered == nil {
		return in
	}
	out := make([]ir.Event, 0, len(in))
	for _, ev := range in {
		out = s.event(out, ev)
	}
	return out
}

func (s *textCallStage) event(out []ir.Event, ev ir.Event) []ir.Event {
	switch ev.Kind {
	case ir.EventPartStart:
		call := ev.Part != nil && ev.Part.Kind == ir.PartToolCall && ev.Part.Call != nil
		if s.holding {
			if call && pikewaycalls.Repeats(s.held.String(), ev.Part.Call.Tool.Name) {
				out = s.cut(out, nil)
			} else {
				out = s.release(out)
			}
		}
		s.native = s.native || call
		if ev.Part != nil && ev.Part.Kind == ir.PartText && ev.Part.Text == "" {
			s.open, s.index, s.start = true, ev.Index, &ev
			s.find = pikewaycalls.Finder{}
			s.sent.Reset()
			return out
		}
	case ir.EventPartDelta:
		if !s.open || ev.Delta == nil {
			break
		}
		if ev.Delta.Opaque != nil || ev.Delta.Text == "" {
			out = s.release(out)
			break
		}
		if s.holding {
			_, _ = s.held.WriteString(ev.Delta.Text)
			if s.held.Len() > maxHeldCalls {
				return s.release(out)
			}
			return out
		}
		text, call := s.find.Next(ev.Delta.Text)
		out = s.text(out, text)
		if call != "" {
			s.holding = true
			_, _ = s.held.WriteString(call)
		}
		return out
	case ir.EventPartEnd:
		if !s.open {
			break
		}
		if s.holding {
			s.end = &ev
			return out
		}
		out = s.release(out)
		s.open = false
	case ir.EventUsage:
		if s.holding {
			s.usage = append(s.usage, ev)
			return out
		}
	case ir.EventResponseEnd:
		if !s.holding {
			break
		}
		if !s.native && ev.Finish != nil && (ev.Finish.Reason == ir.FinishStop || ev.Finish.Reason == ir.FinishToolCalls) {
			if calls, ok := pikewaycalls.Parse(s.held.String(), s.offered); ok {
				index := s.index - s.dropped
				if s.sent.Len() > 0 {
					index++
				}
				out = s.cut(out, s.calls(index, calls))
				if len(calls) > 0 {
					finish := *ev.Finish
					finish.Reason = ir.FinishToolCalls
					ev.Finish = &finish
				}
				return append(out, ev)
			}
		}
		out = s.release(out)
	default:
		out = s.release(out)
	}
	return s.pass(out, ev)
}

// pass delivers an event with the index the client sees.
func (s *textCallStage) pass(out []ir.Event, ev ir.Event) []ir.Event {
	switch ev.Kind {
	case ir.EventPartStart, ir.EventPartDelta, ir.EventPartEnd:
		ev.Index -= s.dropped
	}
	return append(out, ev)
}

// text delivers text of the open part, whose start goes first.
func (s *textCallStage) text(out []ir.Event, text string) []ir.Event {
	if text == "" {
		return out
	}
	out = s.begin(out)
	_, _ = s.sent.WriteString(text)
	return s.pass(out, ir.Event{Kind: ir.EventPartDelta, Index: s.index, Delta: &ir.Delta{Text: text}})
}

// begin delivers the start of the open part once.
func (s *textCallStage) begin(out []ir.Event) []ir.Event {
	if s.start == nil {
		return out
	}
	start := *s.start
	s.start = nil
	return s.pass(out, start)
}

// release delivers everything that is held back as it came.
func (s *textCallStage) release(out []ir.Event) []ir.Event {
	if !s.open {
		return out
	}
	out = s.begin(out)
	out = s.text(out, s.find.Rest()+s.held.String())
	return s.finish(out, nil)
}

// cut ends the open part before its mark and puts calls in place of the held text.
// A part without any other text disappears.
func (s *textCallStage) cut(out, calls []ir.Event) []ir.Event {
	if s.sent.Len() == 0 {
		s.start, s.end, s.open = nil, nil, false
		s.dropped++
	} else if s.end != nil && s.end.Part != nil {
		part := s.end.Part.Clone()
		part.Text = s.sent.String()
		s.end.Part = &part
	}
	return s.finish(out, calls)
}

// finish delivers the events behind the held text, with calls before the usage.
func (s *textCallStage) finish(out, calls []ir.Event) []ir.Event {
	if s.end != nil {
		out = s.pass(out, *s.end)
		s.open = false
	}
	out = append(append(out, calls...), s.usage...)
	s.end, s.usage, s.holding = nil, nil, false
	s.held.Reset()
	return out
}

// calls writes restored calls as parts from index on.
func (s *textCallStage) calls(index int, calls []pikewaycalls.Call) []ir.Event {
	var out []ir.Event
	for i, part := range s.parts(calls) {
		empty := part.Clone()
		empty.Call.Arguments = ""
		out = append(out,
			ir.Event{Kind: ir.EventPartStart, Index: index + i, Part: &empty},
			ir.Event{Kind: ir.EventPartDelta, Index: index + i, Delta: &ir.Delta{Arguments: part.Call.Arguments}},
			ir.Event{Kind: ir.EventPartEnd, Index: index + i, Part: &part})
	}
	return out
}

func (s *textCallStage) parts(calls []pikewaycalls.Call) []ir.Part {
	parts := make([]ir.Part, len(calls))
	for i, c := range calls {
		parts[i] = ir.Part{Kind: ir.PartToolCall, Call: &ir.ToolCall{CallID: s.newID("call_"), Tool: ir.ToolRef{Kind: ir.ToolFunction, Name: c.Name}, Arguments: c.Arguments}}
	}
	return parts
}

// response restores the written calls of a complete reply, which are in its last text.
func (s *textCallStage) response(resp *ir.Response) {
	if s.offered == nil || len(resp.Parts) == 0 || resp.Finish.Reason != ir.FinishStop && resp.Finish.Reason != ir.FinishToolCalls {
		return
	}
	for _, part := range resp.Parts {
		if part.Kind == ir.PartToolCall {
			return
		}
	}
	last := &resp.Parts[len(resp.Parts)-1]
	if last.Kind != ir.PartText {
		return
	}
	var find pikewaycalls.Finder
	text, held := find.Next(last.Text)
	if held == "" {
		return
	}
	calls, ok := pikewaycalls.Parse(held, s.offered)
	if !ok {
		return
	}
	last.Text = text
	if text == "" {
		resp.Parts = resp.Parts[:len(resp.Parts)-1]
	}
	resp.Parts = append(resp.Parts, s.parts(calls)...)
	if len(calls) > 0 {
		resp.Finish.Reason = ir.FinishToolCalls
	}
}
