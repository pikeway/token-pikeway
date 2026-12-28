package convert

import (
	"encoding/json"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// server_search.go keeps searches that xAI ran itself from reaching clients of
// other protocols as tool calls they are expected to execute. Such a call
// becomes an opaque Responses item, which other encoders leave out, and the
// response then ends normally unless it also holds a client tool call.

// serverSearchFilter tracks the calls of one streamed response.
type serverSearchFilter struct {
	parts      map[int]bool // part indices of upstream-run searches
	clientCall bool         // whether the client has a call to execute
}

func filtersServerSearch(route Route) bool {
	return route.Dialect.ServerSearchCalls && route.Client != route.Upstream
}

func isServerSearchPart(p *ir.Part) bool {
	return p != nil && p.Kind == ir.PartToolCall && p.Call != nil &&
		p.Call.Tool.Kind == ir.ToolCustom && openai.IsServerSearchCallID(p.Call.CallID)
}

// filter rewrites the search parts of events in place.
func (f *serverSearchFilter) filter(events []ir.Event, route Route) {
	if !filtersServerSearch(route) {
		return
	}
	for i := range events {
		ev := &events[i]
		switch ev.Kind {
		case ir.EventPartStart:
			switch {
			case isServerSearchPart(ev.Part):
				if f.parts == nil {
					f.parts = map[int]bool{}
				}
				f.parts[ev.Index] = true
				ev.Part = opaqueSearchPart(ev.Part)
			case ev.Part != nil && ev.Part.Kind == ir.PartToolCall:
				f.clientCall = true
			}
		case ir.EventPartDelta:
			if f.parts[ev.Index] {
				ev.Delta = &ir.Delta{}
			}
		case ir.EventPartEnd:
			if f.parts[ev.Index] && ev.Part != nil {
				ev.Part = opaqueSearchPart(ev.Part)
			}
		case ir.EventResponseEnd:
			if ev.Finish != nil && len(f.parts) > 0 && !f.clientCall && ev.Finish.Reason == ir.FinishToolCalls {
				finish := *ev.Finish
				finish.Reason = ir.FinishStop
				ev.Finish = &finish
			}
		}
	}
}

// filterServerSearchCalls applies the same rule to a complete response.
func filterServerSearchCalls(resp *ir.Response, route Route) {
	if resp == nil || !filtersServerSearch(route) {
		return
	}
	found, clientCall := false, false
	for i := range resp.Parts {
		if isServerSearchPart(&resp.Parts[i]) {
			resp.Parts[i] = *opaqueSearchPart(&resp.Parts[i])
			found = true
		} else if resp.Parts[i].Kind == ir.PartToolCall {
			clientCall = true
		}
	}
	if found && !clientCall && resp.Finish.Reason == ir.FinishToolCalls {
		resp.Finish.Reason = ir.FinishStop
	}
}

func opaqueSearchPart(p *ir.Part) *ir.Part {
	raw := []byte(`{"type":"custom_tool_call"}`)
	if p.Call != nil {
		if encoded, err := json.Marshal(map[string]string{
			"type": "custom_tool_call", "call_id": p.Call.CallID, "name": p.Call.Tool.Name, "input": p.Call.Arguments,
		}); err == nil {
			raw = encoded
		}
	}
	return &ir.Part{Kind: ir.PartOpaque, ID: p.ID, Opaque: &ir.OpaqueItem{
		Origin: protocol.ProtocolOpenAIResponses, Type: "custom_tool_call", Raw: raw,
	}}
}
