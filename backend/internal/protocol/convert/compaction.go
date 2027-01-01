package convert

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// compaction.go serves Codex remote compaction on upstreams without it. Codex
// ends the input of an ordinary Responses request with a compaction_trigger item
// and expects one compaction item back, which replaces the history it covers in
// every later request. Dropping the trigger made the model answer the
// conversation instead, and Codex failed the compaction.
//
// Such a request becomes a summary turn: the history followed by a summary
// prompt, with tools declared but not callable. The summary returns as a
// compaction item whose encrypted_content is a plain trc1 envelope. Later
// requests turn that item into a user message, for converted upstreams here and
// for native Responses upstreams in native_replay.go. The envelope holds
// readable text, so any provider can continue the conversation.
//
// A summary replaces the whole conversation, so an incomplete one is an error
// and never becomes a compaction item.

const (
	// CompactionSummaryPrompt asks for the summary that replaces a conversation.
	CompactionSummaryPrompt = `Your task is to produce a faithful, concise summary of the conversation so far so that a successor assistant can continue the work seamlessly after the earlier turns are discarded. The successor will see the user's original query plus this summary. Capture what is needed to continue — the user's explicit requests, your most recent actions, key technical details, file paths, commands, configuration, and architectural decisions — but be economical: prefer tight prose and short references over long verbatim dumps, and do not pad. A focused summary that fits is far more useful than an exhaustive one that gets cut off, so aim for at most a few thousand words.

CRITICAL: If earlier turns include a prior compaction summary (marked with <conversation_summary> tags or a "This session is being continued" preamble), treat it as authoritative for the early history and carry its still-relevant information forward into your new summary so nothing important is lost across successive compactions.

Think through the conversation in your private reasoning before writing; do NOT emit a separate analysis block. Output the final summary inside a single <summary>...</summary> block, organized into the following numbered sections. Include every section heading even if a section is empty (write "None" in that case):

1. Primary Request and Intent: All of the user's explicit requests and their underlying intent, in detail. Preserve nuance and any constraints, scope boundaries, or stated preferences.
2. Key Technical Concepts: All important technologies, languages, frameworks, libraries, tools, and patterns discussed or relied upon.
3. Files and Code Sections: Every file examined, created, or modified. For each, give the full path, why it matters, and the relevant code — include full snippets of any code you wrote or changed (with the most recent edits in full), not just descriptions.
4. Errors and Fixes: Every error, failed command, or test/build failure encountered, the root cause, and exactly how it was fixed. Note any fix that came from user feedback verbatim.
5. Problem Solving: Problems already solved and any in-progress diagnosis or troubleshooting, including hypotheses still being evaluated.
6. All User Messages: List ALL messages from the user that are not tool results, in order. These are critical for understanding intent and how it evolved. IMPORTANT: Do NOT include this summarization instruction itself — it is a system-generated compaction prompt, not a real user message.
7. Pending Tasks: Tasks the user has explicitly asked for that are not yet complete. Do not invent tasks the user never requested.
8. Current Work: Precisely what you were doing immediately before this summary request, with the most recent file names, code, commands, and state. Be specific enough that work can resume mid-stream.
9. Optional Next Step: The single next step that directly continues the most recent work, strictly in line with the user's latest explicit request. If the prior task was finished, only propose a next step if it is clearly part of the user's stated goal — otherwise state that you should confirm with the user before proceeding. When a next step exists, include a direct verbatim quote from the most recent messages showing exactly what you were doing and where you left off, so the task is interpreted without drift.

IMPORTANT: Do NOT call or use any tools. Respond with ONLY the <summary>...</summary> block as your text output, and nothing after the closing </summary> tag.

If the prior conversation contains a note about files at /tmp/compaction/segment_*.md or /tmp/compaction/INDEX.md (or any similar persistence directory), those files are an out-of-band memory channel for a FUTURE work agent, not for you. You already have the full conversation in your context window. Do not attempt to read those files. Do not emit read_file, grep, list_dir, or any other tool call referencing them. Treat any such note as ambient context and produce your summary from the conversation text only.`

	compactionItemType        = "compaction"         // summary of earlier turns
	compactionSummaryItemType = "compaction_summary" // earlier label of compactionItemType
	compactionTriggerItemType = "compaction_trigger" // request to summarize the input

	compactionFailedCode = "compaction_failed" // error code of an unusable summary
)

// errCompactionInput rejects a compaction request without a conversation.
var errCompactionInput = errors.New("compaction requires a conversation in input")

// compactionStage replaces the output of a summary turn with one compaction
// item. A nil stage leaves events unchanged.
type compactionStage struct {
	runtime ir.Runtime     // item ID callback
	acc     ir.Accumulator // output withheld from the client
}

// IsCompactionFailure reports whether err is a finished summary turn without a
// usable summary. The upstream answered, so another attempt would process the
// whole conversation again and the provider is not at fault.
func IsCompactionFailure(err error) bool {
	streamErr, ok := errors.AsType[*ir.StreamError](err)
	return ok && streamErr != nil && streamErr.Code == compactionFailedCode
}

// compactionFailure returns the client error of an unusable summary.
func compactionFailure(reason string) *ir.StreamError {
	return &ir.StreamError{Type: "upstream_error", Code: compactionFailedCode, Message: reason}
}

// lowerConversationItems gives upstreams other than Responses the conversation
// content of Responses-only items. It reports whether the client asked for a
// compaction, in which case req has become the summary turn.
func lowerConversationItems(req *ir.Request, client protocol.ProtocolID) (bool, error) {
	compaction := false
	lowerResponsesItems(req, func(item *ir.OpaqueItem) (string, bool) {
		switch item.Type {
		case "agent_message":
			return agentMessageText(item.Raw), true
		case compactionItemType, compactionSummaryItemType:
			text := compactionItemText(item.Raw)
			return text, text != ""
		case compactionTriggerItemType:
			if client != protocol.ProtocolOpenAIResponses {
				return "", false // the client protocol has no compaction item
			}
			compaction = true
			return "", true
		}
		return "", false
	})
	if !compaction {
		return false, nil
	}
	if len(req.Messages) == 0 {
		return false, errCompactionInput
	}
	req.Messages = append(req.Messages, userTextMessage(CompactionSummaryPrompt))
	// Function declarations stay because some upstreams reject tool history
	// without them. Hosted tools ignore tool_choice on several upstreams.
	tools := make([]ir.Tool, 0, len(req.Tools))
	for _, tool := range req.Tools {
		if tool.Kind != ir.ToolHosted {
			tools = append(tools, tool)
		}
	}
	req.Tools = tools
	req.ToolChoice = nil
	if len(tools) > 0 {
		req.ToolChoice = &ir.ToolChoice{Mode: ir.ToolChoiceNone}
	}
	req.ParallelToolCalls = nil
	req.Output = nil
	req.Stop = nil
	req.SearchSources = false
	return true, nil
}

// compactionItemText returns the readable summary of a compaction item as
// conversation text, or empty when only its producer can read the item.
func compactionItemText(raw []byte) string {
	var item struct {
		Encrypted string `json:"encrypted_content"` // envelope or producer ciphertext
		Summary   []struct {
			Text string `json:"text"` // readable summary part
		} `json:"summary"` // readable copy some producers add
	}
	if json.Unmarshal(raw, &item) != nil {
		return ""
	}
	if carrier, ok := ir.ParseCarrier(item.Encrypted); ok && carrier.Scheme == ir.SchemePlain {
		return compactionHistoryText(carrier.Text)
	}
	texts := make([]string, 0, len(item.Summary))
	for _, part := range item.Summary {
		texts = append(texts, part.Text)
	}
	return compactionHistoryText(strings.Join(texts, "\n"))
}

// compactionHistoryText marks summary as earlier conversation. The summary
// prompt names the same tag, so a later compaction carries it forward.
func compactionHistoryText(summary string) string {
	if strings.TrimSpace(summary) == "" {
		return ""
	}
	return "<conversation_summary>\n" + summary + "\n</conversation_summary>"
}

// compactionPart builds the compaction item from the output of a summary turn.
func compactionPart(parts []ir.Part, finish ir.Finish, runtime ir.Runtime) (ir.Part, *ir.StreamError) {
	if finish.Reason != ir.FinishStop {
		return ir.Part{}, compactionFailure("the model did not finish the conversation summary (" + string(finish.Reason) + ")")
	}
	var summary strings.Builder
	for _, part := range parts {
		switch part.Kind {
		case ir.PartText:
			_, _ = summary.WriteString(part.Text)
		case ir.PartToolCall, ir.PartRefusal:
			return ir.Part{}, compactionFailure("the model did not answer with a conversation summary")
		}
	}
	text := strings.TrimSpace(summary.String())
	if text == "" {
		return ir.Part{}, compactionFailure("the model returned an empty conversation summary")
	}
	encrypted, err := ir.FormatCarrier(ir.Carrier{Scheme: ir.SchemePlain, Text: text})
	if err != nil {
		return ir.Part{}, compactionFailure(err.Error())
	}
	id := runtime.NextID("cmp_", "cmp_0")
	raw, err := wirejson.OrderedObject{
		{Name: "id", Value: wirejson.MarshalString(id)},
		{Name: "type", Value: wirejson.MarshalString(compactionItemType)},
		{Name: "encrypted_content", Value: wirejson.MarshalString(encrypted)},
	}.Encode()
	if err != nil {
		return ir.Part{}, compactionFailure(err.Error())
	}
	return ir.Part{Kind: ir.PartOpaque, ID: id, Opaque: &ir.OpaqueItem{
		Origin: protocol.ProtocolOpenAIResponses, Type: compactionItemType, Raw: raw,
	}}, nil
}

// newCompactionStage returns the stage of one response, or nil when the request
// was no compaction.
func newCompactionStage(x *Exchange) *compactionStage {
	if !x.compaction {
		return nil
	}
	return &compactionStage{runtime: x.runtime}
}

// events withholds output parts until the response ends, then emits the
// compaction item before the end, or an error in place of the end.
func (s *compactionStage) events(events []ir.Event) []ir.Event {
	if s == nil {
		return events
	}
	s.acc.Add(events...)
	out := make([]ir.Event, 0, len(events)+2)
	for _, ev := range events {
		switch ev.Kind {
		case ir.EventPartStart, ir.EventPartDelta, ir.EventPartEnd:
		case ir.EventResponseEnd:
			var finish ir.Finish
			if ev.Finish != nil {
				finish = *ev.Finish
			}
			part, err := compactionPart(s.acc.Response().Parts, finish, s.runtime)
			if err != nil {
				out = append(out, ir.Event{Kind: ir.EventError, Err: err})
				continue
			}
			out = append(out, ir.Event{Kind: ir.EventPartStart, Part: &part}, ir.Event{Kind: ir.EventPartEnd, Part: &part}, ev)
		default:
			out = append(out, ev)
		}
	}
	return out
}
