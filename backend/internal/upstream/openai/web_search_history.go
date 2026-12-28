package openai

import (
	"bytes"
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// web_search_history.go declares web search for replayed histories. ChatGPT
// refuses a history containing web_search_call items when the request offers no
// web search tool, which happens when Codex compacts a conversation without
// tools.

// EnsureWebSearchToolForHistory adds a cached-only web search tool to a decoded
// request that needs one. Responses Lite refuses hosted tools at the top level,
// so there the tool is carried by an additional_tools input item. A request
// that offered no tools keeps that meaning through tool_choice "none".
func EnsureWebSearchToolForHistory(reqBody map[string]any, responsesLite bool) bool {
	input, _ := reqBody["input"].([]any)
	topLevel, _ := reqBody["tools"].([]any)
	searched, offered := false, len(topLevel) > 0
	var carrier map[string]any
	for _, raw := range input {
		item, _ := raw.(map[string]any)
		switch item["type"] {
		case "web_search_call":
			searched = true
		case "additional_tools":
			tools, _ := item["tools"].([]any)
			if offersWebSearch(tools) {
				return false
			}
			offered = offered || len(tools) > 0
			if carrier == nil {
				carrier = item
			}
		}
	}
	if !searched || offersWebSearch(topLevel) {
		return false
	}

	tool := map[string]any{"type": "web_search", "external_web_access": false}
	switch {
	case !responsesLite:
		reqBody["tools"] = append(topLevel, tool)
	case carrier != nil:
		tools, _ := carrier["tools"].([]any)
		carrier["tools"] = append(tools, tool)
	default:
		// A compaction trigger has to stay the last item.
		at := len(input)
		if last, _ := input[at-1].(map[string]any); last["type"] == "compaction_trigger" {
			at--
		}
		reqBody["input"] = slices.Insert(input, at, any(map[string]any{"type": "additional_tools", "role": "developer", "tools": []any{tool}}))
	}
	if !offered {
		reqBody["tool_choice"] = "none"
	}
	return true
}

// EnsureWebSearchToolForHistoryBody is EnsureWebSearchToolForHistory for an
// encoded request.
func EnsureWebSearchToolForHistoryBody(body []byte, responsesLite bool) ([]byte, bool, error) {
	if !bytes.Contains(body, []byte("web_search_call")) {
		return body, false, nil
	}
	var reqBody map[string]any
	if err := wirejson.DecodeUseNumber(body, &reqBody); err != nil {
		return body, false, err
	}
	if !EnsureWebSearchToolForHistory(reqBody, responsesLite) {
		return body, false, nil
	}
	next, err := wirejson.Marshal(reqBody)
	if err != nil {
		return body, false, err
	}
	return next, true, nil
}

func offersWebSearch(tools []any) bool {
	return slices.ContainsFunc(tools, func(raw any) bool {
		tool, _ := raw.(map[string]any)
		toolType, _ := tool["type"].(string)
		return strings.HasPrefix(toolType, "web_search")
	})
}
