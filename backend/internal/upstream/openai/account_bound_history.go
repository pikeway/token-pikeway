package openai

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// account_bound_history.go repairs a request whose history belongs to another
// upstream account. Some relays reject such history without an error code.

// accountBoundHistoryMessage starts the lowercase rejection text. Matching only
// the start keeps an error that quotes customer text from causing a retry.
const accountBoundHistoryMessage = "this request contains account-bound history or file references"

// removeAccountBoundHistory drops reasoning, encrypted compactions, and the
// server IDs of plain messages and tool calls. A tool call ID could still demand
// its dropped reasoning item.
//
// It returns false when nothing encrypted was removed, or when the remaining
// request still needs the original account. Removing those references would lose
// customer content.
func removeAccountBoundHistory(body []byte) ([]byte, bool, error) {
	var request map[string]any
	if err := wirejson.DecodeUseNumber(body, &request); err != nil {
		return nil, false, fmt.Errorf("decode account-bound history: %w", err)
	}
	input, _ := request["input"].([]any)
	kept := make([]any, 0, len(input))
	removedCiphertext := false
	for _, raw := range input {
		item, ok := raw.(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		_, encrypted := item["encrypted_content"]
		kind, _ := item["type"].(string)
		switch strings.TrimSpace(kind) {
		case "reasoning":
			removedCiphertext = removedCiphertext || encrypted
			continue
		case "compaction", "compaction_summary":
			if encrypted {
				removedCiphertext = true
				continue
			}
		case "", "message", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output":
			delete(item, "id")
		}
		kept = append(kept, item)
	}
	if !removedCiphertext || len(kept) == 0 {
		return nil, false, nil
	}
	request["input"] = kept
	updated, err := wirejson.Marshal(request)
	if err != nil {
		return nil, false, fmt.Errorf("encode request without account-bound history: %w", err)
	}
	root := wirejson.ParseView(updated)
	if filledReference(root.Get("previous_response_id")) || filledReference(root.Get("conversation")) ||
		hasAccountReference(root.Get("input")) || hasAccountReference(root.Get("tools")) {
		return nil, false, nil
	}
	return updated, true, nil
}

// hasAccountReference finds ciphertext, files, containers, and stored items that
// only the original account can read. A false positive only returns the original
// upstream error to the client.
func hasAccountReference(value gjson.Result) bool {
	found := false
	value.ForEach(func(key, nested gjson.Result) bool {
		switch key.String() {
		case "encrypted_content", "file_id", "file_ids", "vector_store_ids", "container_id":
			found = filledReference(nested)
		case "container":
			found = nested.Type == gjson.String && nested.Str != ""
		case "type":
			found = nested.String() == "item_reference"
		case "parameters":
			// A tool schema may name a property file_id.
			return true
		}
		if !found && (nested.IsObject() || nested.IsArray()) {
			found = hasAccountReference(nested)
		}
		return !found
	})
	return found
}

// filledReference reports a reference field with a usable value.
func filledReference(value gjson.Result) bool {
	switch {
	case !value.Exists() || value.Type == gjson.Null:
		return false
	case value.Type == gjson.String:
		return strings.TrimSpace(value.Str) != ""
	case value.IsArray():
		return value.Get("#").Int() > 0
	}
	return true
}
