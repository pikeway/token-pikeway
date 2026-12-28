package messages

import (
	"encoding/json"
	"encoding/json/jsontext"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// web_search.go presents a hosted Responses web_search_call as the pair of
// blocks Anthropic uses for its own web search, so clients such as Claude Code
// show that a search ran and which pages it used.

// webSearchIDPrefix marks search blocks that Anthropic did not issue. Replay
// filters recognize it and keep such blocks out of Anthropic requests, which
// would refuse results without encrypted content.
const webSearchIDPrefix = "srvtoolu_ws_"

type webSearchResult struct {
	Type  string `json:"type"`  // always web_search_result
	URL   string `json:"url"`   // page address
	Title string `json:"title"` // page address again; Responses reports no title
}

// webSearchBlocks returns the invocation and result blocks of a completed
// web_search_call. Anything else, including unfinished calls, reports false.
// The action is read leniently because its shape varies between action types.
func webSearchBlocks(item *ir.OpaqueItem) (call, result jsontext.Value, ok bool) {
	if item == nil || item.Origin != protocol.ProtocolOpenAIResponses || item.Type != "web_search_call" {
		return nil, nil, false
	}
	var search struct {
		ID     string         `json:"id"`     // Responses item ID
		Status string         `json:"status"` // item lifecycle status
		Action map[string]any `json:"action"` // performed search action
	}
	if json.Unmarshal(item.Raw, &search) != nil || search.Status != "completed" {
		return nil, nil, false
	}
	query, _ := search.Action["query"].(string)
	if queries, _ := search.Action["queries"].([]any); query == "" && len(queries) > 0 {
		query, _ = queries[0].(string)
	}
	results := []webSearchResult{}
	add := func(value any) {
		if page, _ := value.(string); page != "" {
			results = append(results, webSearchResult{Type: "web_search_result", URL: page, Title: page})
		}
	}
	if sources, listed := search.Action["sources"].([]any); listed {
		for _, source := range sources {
			if entry, _ := source.(map[string]any); entry != nil {
				add(entry["url"])
			}
		}
	} else if search.Action["type"] == "open_page" {
		add(search.Action["url"])
	}

	id := webSearchIDPrefix + strings.TrimPrefix(search.ID, "ws_")
	call, err := json.Marshal(map[string]any{
		"type": "server_tool_use", "id": id, "name": "web_search", "input": map[string]string{"query": query},
	})
	if err != nil {
		return nil, nil, false
	}
	result, err = json.Marshal(map[string]any{
		"type": "web_search_tool_result", "tool_use_id": id, "content": results,
	})
	return call, result, err == nil
}
