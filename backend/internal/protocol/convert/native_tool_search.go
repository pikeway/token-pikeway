package convert

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// native_tool_search.go maps the ToolSearch tool of Messages clients to the
// client-executed tool_search of Responses. Deferred tools then stay out of the
// top-level tools: each search result carries the definitions it revealed. The
// start of the prompt is the same before and after a search, so the cache holds.

// messagesToolSearchName is the tool Messages clients search deferred tools with.
const messagesToolSearchName = "ToolSearch"

// revealedTool is one definition inside tool_search_output.tools.
type revealedTool struct {
	Type         string         `json:"type"`                 // literal "function"
	Name         string         `json:"name"`                 // tool name
	Description  string         `json:"description,omitzero"` // tool description
	DeferLoading bool           `json:"defer_loading"`        // always true for revealed tools
	Strict       bool           `json:"strict"`               // Messages schemas are not strict
	Parameters   jsontext.Value `json:"parameters,omitzero"`  // JSON Schema of the arguments
}

// useNativeToolSearch rewrites req for a target with NativeToolSearch and
// reports whether it did. Requests keep plain functions when they declare no
// ToolSearch, force a tool that the native form cannot force, or defer a tool
// whose name the target does not accept unchanged.
func useNativeToolSearch(req *ir.Request, coords *sourceCoords, route Route) (bool, []ir.Loss) {
	if !route.Dialect.NativeToolSearch || route.Client != protocol.ProtocolAnthropicMessages || route.Upstream != protocol.ProtocolOpenAIResponses {
		return false, nil
	}
	declared := false
	tools := make(map[string]ir.Tool, len(req.Tools))
	deferred := make(map[string]bool)
	for _, t := range req.Tools {
		if t.Kind != ir.ToolFunction {
			continue
		}
		tools[t.Name] = t
		if t.DeferLoading != nil && *t.DeferLoading {
			deferred[t.Name] = true
			if _, changed := sanitizeExecutableToolName(t.Name, route.Dialect.ToolNameMaxBytes); changed {
				return false, nil
			}
		} else if t.Name == messagesToolSearchName {
			declared = true
		}
	}
	if !declared {
		return false, nil
	}
	if c := req.ToolChoice; c != nil && c.Mode == ir.ToolChoiceTool && (c.Tool.Name == messagesToolSearchName || deferred[c.Tool.Name]) {
		return false, nil
	}

	var losses []ir.Loss
	kept := make([]ir.Tool, 0, len(req.Tools))
	var keptIdx []int
	for i, t := range req.Tools {
		source := coords.origToolIndex(i)
		if t.Kind == ir.ToolFunction && deferred[t.Name] {
			losses = append(losses, ir.Loss{Kind: ir.LossToolLowered, Path: fmt.Sprintf("tools[%d]", source), Detail: "deferred"})
			continue
		}
		if t.Kind == ir.ToolFunction && t.Name == messagesToolSearchName {
			members := map[string]jsontext.Value{"execution": jsontext.Value(`"client"`)}
			if len(t.InputSchema) > 0 {
				members["parameters"] = t.InputSchema
			}
			t = ir.Tool{Kind: ir.ToolClientSearch, Description: t.Description, Cache: t.Cache, Extra: responsesExtra(members)}
		}
		kept = append(kept, t)
		keptIdx = append(keptIdx, source)
	}
	req.Tools = kept
	coords.toolIdx = keptIdx
	losses = append(losses, rewriteSearchHistory(req, coords, tools)...)
	return true, losses
}

// rewriteSearchHistory turns earlier ToolSearch calls and results into their
// native items. A native result has no field for text, so its text moves into
// the user message after the tool results.
func rewriteSearchHistory(req *ir.Request, coords *sourceCoords, tools map[string]ir.Tool) []ir.Loss {
	var losses []ir.Loss
	searches := make(map[string]bool)
	var messages []ir.Message
	var msgIdx []int
	var partIdx [][]int
	var pending []ir.Part
	// flush puts the pending result text in front of a user turn, or into one of its own.
	flush := func(next *ir.Message, nextParts *[]int) {
		if len(pending) == 0 {
			return
		}
		if next != nil && next.Role == ir.RoleUser {
			next.Parts = append(slices.Clone(pending), next.Parts...)
			*nextParts = append(slices.Repeat([]int{-1}, len(pending)), *nextParts...)
		} else {
			messages = append(messages, ir.Message{Role: ir.RoleUser, Parts: slices.Clone(pending)})
			msgIdx = append(msgIdx, -1)
			partIdx = append(partIdx, slices.Repeat([]int{-1}, len(pending)))
		}
		pending = nil
	}
	for m, msg := range req.Messages {
		msg.Parts = slices.Clone(msg.Parts)
		parts := coords.partIdx[m]
		for p := range msg.Parts {
			part := &msg.Parts[p]
			switch {
			case part.Kind == ir.PartToolCall && part.Call != nil && part.Call.Tool.Kind == ir.ToolFunction && part.Call.Tool.Name == messagesToolSearchName:
				searches[part.Call.CallID] = true
				call := *part.Call
				call.Tool = ir.ToolRef{Kind: ir.ToolClientSearch}
				if !strings.HasPrefix(strings.TrimSpace(call.Arguments), "{") {
					call.Arguments = "{}"
				}
				part.Call = &call
				part.Extra = nativeSearchExtra()
				losses = append(losses, ir.Loss{Kind: ir.LossToolLowered, Path: coords.origPartPath(m, p), Detail: "native_search"})
			case part.Kind == ir.PartToolResult && part.Result != nil && searches[part.Result.CallID]:
				definitions, text := splitSearchResult(part.Result, tools)
				if text != "" {
					pending = append(pending, ir.Part{Kind: ir.PartText, Text: text})
				}
				part.Result = &ir.ToolResult{
					CallID: part.Result.CallID, Tool: ir.ToolRef{Kind: ir.ToolClientSearch},
					Content: []ir.Part{{Kind: ir.PartText, Text: definitions}},
				}
				part.Extra = nativeSearchExtra()
				losses = append(losses, ir.Loss{Kind: ir.LossToolLowered, Path: coords.origPartPath(m, p), Detail: "native_search"})
			}
		}
		if msg.Role != ir.RoleTool {
			flush(&msg, &parts)
		}
		messages = append(messages, msg)
		msgIdx = append(msgIdx, coords.msgIdx[m])
		partIdx = append(partIdx, parts)
	}
	flush(nil, nil)
	req.Messages, coords.msgIdx, coords.partIdx = messages, msgIdx, partIdx
	return losses
}

// splitSearchResult returns the definitions a search result refers to, as a
// JSON array, and the text it holds beside them.
func splitSearchResult(result *ir.ToolResult, tools map[string]ir.Tool) (string, string) {
	revealed := make([]revealedTool, 0, len(result.Content))
	seen := make(map[string]bool)
	var texts []string
	for _, part := range result.Content {
		if part.Kind == ir.PartText && part.Text != "" {
			texts = append(texts, part.Text)
		}
		if part.Kind != ir.PartToolReference || part.ToolRef == nil || seen[part.ToolRef.Name] {
			continue
		}
		t, known := tools[part.ToolRef.Name]
		if !known {
			continue
		}
		seen[t.Name] = true
		revealed = append(revealed, revealedTool{
			Type: "function", Name: t.Name, Description: t.Description, DeferLoading: true, Parameters: t.InputSchema,
		})
	}
	raw, err := json.Marshal(revealed, json.Deterministic(true))
	if err != nil {
		return "[]", strings.Join(texts, "\n")
	}
	return string(raw), strings.Join(texts, "\n")
}

// nativeSearchExtra returns the fields Codex sends with its own search items.
func nativeSearchExtra() ir.Extra {
	return responsesExtra(map[string]jsontext.Value{
		"execution": jsontext.Value(`"client"`), "status": jsontext.Value(`"completed"`),
	})
}

// responsesExtra wraps members the Responses encoder writes as they are.
func responsesExtra(members map[string]jsontext.Value) ir.Extra {
	return ir.Extra{Origin: protocol.ProtocolOpenAIResponses, Members: members}
}

// restoreSearchEvents gives native search calls the name the client declared.
func restoreSearchEvents(events []ir.Event, native bool) []ir.Event {
	if !native {
		return events
	}
	for i, ev := range events {
		if ev.Part != nil && ev.Part.Kind == ir.PartToolCall && ev.Part.Call != nil && ev.Part.Call.Tool.Kind == ir.ToolClientSearch {
			events[i] = ev.Clone()
			restoreSearchCall(events[i].Part.Call)
		}
	}
	return events
}

// restoreSearchCall turns one native search call back into a ToolSearch call.
func restoreSearchCall(call *ir.ToolCall) {
	if call != nil && call.Tool.Kind == ir.ToolClientSearch {
		call.Tool = ir.ToolRef{Kind: ir.ToolFunction, Name: messagesToolSearchName}
	}
}
