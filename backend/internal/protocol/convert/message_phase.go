package convert

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// message_phase.go handles answers that consist of several assistant messages.
// Codex models comment on their work in messages of phase commentary before the
// final_answer. Other protocols have neither phases nor, in Chat and Gemini,
// separate messages in one answer.

const (
	phaseCommentary  = "commentary"   // text that accompanies ongoing work
	phaseFinalAnswer = "final_answer" // text that completes the turn
	phaseLossDetail  = "phase"        // names the dropped phase in a loss record
)

// messageStage adapts the messages of a Responses answer to other clients. Where
// the client joins all text, a blank line separates messages. Where it asked for
// JSON, commentary becomes reasoning, because it would make the text invalid.
type messageStage struct {
	off       bool   // messages reach the client as they are
	joined    bool   // the client joins the text of all messages
	jsonOnly  bool   // the client parses the text as JSON
	id, phase string // message of the last text part
	started   bool   // a text part was seen
	boundary  bool   // a new message started since the last delivered text
	last      rune   // last delivered rune, zero before the first text

	open      bool   // a text part is being streamed
	aside     bool   // the open part is delivered as reasoning
	written   bool   // the open part has delivered text
	separator string // blank line written before the open part
}

// adaptRequestPhases removes phases that the upstream protocol cannot carry. For
// Responses models that use them it restores the phases of history from clients
// without phases: text before a tool call is commentary, other text an answer.
func adaptRequestPhases(req *ir.Request, coords *sourceCoords, route Route) []ir.Loss {
	if route.Upstream == protocol.ProtocolOpenAIResponses {
		if route.Dialect.MessagePhases {
			restorePhases(req.Messages)
		}
		return nil
	}
	var losses []ir.Loss
	for m := range req.Messages {
		parts := req.Messages[m].Parts
		for p := range parts {
			if parts[p].Phase == "" {
				continue
			}
			parts[p].Phase = ""
			if path := coords.origPartPath(m, p); path != "" {
				losses = append(losses, ir.Loss{Kind: ir.LossExtraDropped, Path: path, Detail: phaseLossDetail})
			}
		}
	}
	return losses
}

// restorePhases labels the assistant text of messages.
func restorePhases(messages []ir.Message) {
	working := false // a tool call of the same turn follows
	for _, message := range slices.Backward(messages) {
		switch message.Role {
		case ir.RoleUser:
			working = false
		case ir.RoleAssistant:
			for p, part := range slices.Backward(message.Parts) {
				switch {
				case part.Call != nil && part.Call.Tool.Kind != ir.ToolHosted:
					working = true
				case part.Kind == ir.PartText && working:
					message.Parts[p].Phase = phaseCommentary
				case part.Kind == ir.PartText:
					message.Parts[p].Phase = phaseFinalAnswer
				}
			}
		}
	}
}

// newMessageStage configures the stage for a client request.
func newMessageStage(route Route, req *ir.Request) *messageStage {
	return &messageStage{
		off:      route.Upstream != protocol.ProtocolOpenAIResponses || route.Client == protocol.ProtocolOpenAIResponses,
		joined:   route.Client == protocol.ProtocolOpenAIChatCompletions || route.Client == protocol.ProtocolGeminiGenerateContent,
		jsonOnly: req != nil && req.Output != nil && strings.HasPrefix(req.Output.Kind, "json"),
	}
}

// start adapts the opening state of a part.
func (s *messageStage) start(p *ir.Part) {
	s.open = p.Kind == ir.PartText || p.Kind == ir.PartRefusal
	if !s.open {
		return
	}
	s.boundary = s.boundary || s.started && (p.ID != s.id || p.Phase != s.phase)
	s.id, s.phase, s.started = p.ID, p.Phase, true
	s.written, s.separator = false, ""
	s.aside = s.jsonOnly && p.Kind == ir.PartText && p.Phase == phaseCommentary
	p.Phase = ""
	if s.aside {
		textToReasoning(p)
	} else {
		p.Text = s.text(p.Text)
	}
}

// text returns text of the open part with the separator due before it.
func (s *messageStage) text(text string) string {
	if text == "" || !s.joined {
		return text
	}
	if first, _ := utf8.DecodeRuneInString(text); !s.written && s.boundary && s.last != 0 &&
		!unicode.IsSpace(s.last) && !unicode.IsSpace(first) {
		s.separator = "\n\n"
		text = s.separator + text
	}
	s.written, s.boundary = true, false
	s.last, _ = utf8.DecodeLastRuneInString(text)
	return text
}

// end adapts the complete part at index and records the loss of its phase.
func (s *messageStage) end(p *ir.Part, index int, losses *[]ir.Loss) {
	if !s.open {
		return
	}
	s.open = false
	if p.Phase != "" || s.phase != "" {
		p.Phase = ""
		*losses = append(*losses, ir.Loss{Kind: ir.LossExtraDropped, Path: fmt.Sprintf("parts[%d]", index), Detail: phaseLossDetail})
	}
	switch {
	case s.aside:
		textToReasoning(p)
		return
	case s.written:
		p.Text = s.separator + p.Text
	default:
		p.Text = s.text(p.Text)
	}
	for i := range p.Annotations {
		for _, offset := range []**int64{&p.Annotations[i].StartIndex, &p.Annotations[i].EndIndex} {
			if *offset != nil {
				*offset = new(**offset + int64(len(s.separator)))
			}
		}
	}
}

// textToReasoning delivers a text part as reasoning.
func textToReasoning(p *ir.Part) {
	p.Kind, p.Annotations = ir.PartReasoning, nil
	p.Reasoning = &ir.Reasoning{Summary: true}
	if p.Text != "" {
		p.Reasoning.Segments = []string{p.Text}
		p.Text = ""
	}
}

// events adapts decoded stream events.
func (s *messageStage) events(events []ir.Event, losses *[]ir.Loss) []ir.Event {
	if s.off {
		return events
	}
	for i := range events {
		ev := &events[i]
		switch {
		case ev.Kind == ir.EventPartStart && ev.Part != nil:
			s.start(ev.Part)
		case ev.Kind == ir.EventPartDelta && ev.Delta != nil && ev.Delta.Opaque == nil && s.open && !s.aside:
			ev.Delta = ev.Delta.Clone()
			ev.Delta.Text = s.text(ev.Delta.Text)
		case ev.Kind == ir.EventPartEnd && ev.Part != nil:
			s.end(ev.Part, ev.Index, losses)
		}
	}
	return events
}

// response adapts a buffered response.
func (s *messageStage) response(resp *ir.Response, losses *[]ir.Loss) {
	if s.off {
		return
	}
	for i := range resp.Parts {
		part := &resp.Parts[i]
		opening := *part
		opening.Text = ""
		s.start(&opening)
		s.end(part, i, losses)
	}
}
