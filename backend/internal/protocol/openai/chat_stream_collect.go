package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
)

// chat_stream_collect.go is the inverse of ChatResponseChunks. Compatible
// upstreams sometimes answer a buffered request with a stream, while the client
// can only read one JSON document. Folding works on raw objects, so parallel
// choices and vendor fields survive without a typed model of either shape.

// chatFragmentFields names the string members whose stream values are pieces of
// one text. Every other string is complete in each chunk that carries it.
var chatFragmentFields = map[string]bool{
	"content": true, "refusal": true, "reasoning_content": true, "reasoning": true,
	"arguments": true, "input": true, "text": true, "summary": true, "data": true, "transcript": true,
}

// chatStreamChoice accumulates one parallel choice.
type chatStreamChoice struct {
	fields  map[string]any // members outside the delta, such as finish_reason
	message map[string]any // merged delta
}

// ChatChunksResponse joins the chunks of one Chat Completions stream into the
// chat.completion object a buffered request expects. Callers check stream errors
// and completion evidence first. Chunks without any choice return an error.
func ChatChunksResponse(chunks [][]byte) ([]byte, error) {
	root := map[string]any{}
	choices := map[int]*chatStreamChoice{}
	for _, raw := range chunks {
		chunk, err := decodeChatObject(raw)
		if err != nil {
			return nil, err
		}
		values, _ := chunk["choices"].([]any)
		delete(chunk, "choices")
		copyPresent(root, chunk)
		for position, value := range values {
			fields, ok := value.(map[string]any)
			if !ok {
				continue
			}
			index := chatIndex(fields, position)
			choice := choices[index]
			if choice == nil {
				choice = &chatStreamChoice{fields: map[string]any{}, message: map[string]any{"role": "assistant", "content": nil}}
				choices[index] = choice
			}
			// Some relays send complete messages inside stream chunks.
			for _, member := range []string{"delta", "message"} {
				if delta, ok := fields[member].(map[string]any); ok {
					mergeChatDelta(choice.message, delta)
				}
				delete(fields, member)
			}
			if logprobs, ok := fields["logprobs"].(map[string]any); ok {
				held, _ := choice.fields["logprobs"].(map[string]any)
				if held == nil {
					held = map[string]any{}
					choice.fields["logprobs"] = held
				}
				mergeChatDelta(held, logprobs)
				delete(fields, "logprobs")
			}
			copyPresent(choice.fields, fields)
		}
	}
	if len(choices) == 0 {
		return nil, errors.New("chat stream has no choices")
	}
	ordered := make([]any, 0, len(choices))
	for _, index := range slices.Sorted(maps.Keys(choices)) {
		choice := choices[index]
		if calls, ok := choice.message["tool_calls"].([]any); ok {
			for _, call := range calls {
				if object, ok := call.(map[string]any); ok {
					delete(object, "index") // position carries the order in a complete message
				}
			}
		}
		choice.fields["index"] = index
		choice.fields["message"] = choice.message
		if _, ok := choice.fields["finish_reason"]; !ok {
			choice.fields["finish_reason"] = nil
		}
		ordered = append(ordered, choice.fields)
	}
	root["object"] = "chat.completion"
	root["choices"] = ordered
	return json.Marshal(root)
}

// decodeChatObject decodes one chunk and keeps the spelling of its numbers.
func decodeChatObject(raw []byte) (map[string]any, error) {
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	return object, nil
}

// copyPresent copies members of src to dst. A null never erases a held value.
func copyPresent(dst, src map[string]any) {
	for key, value := range src {
		if _, held := dst[key]; value != nil || !held {
			dst[key] = value
		}
	}
}

// mergeChatDelta folds one delta object into the values held in dst.
func mergeChatDelta(dst, delta map[string]any) {
	for key, value := range delta {
		switch value := value.(type) {
		case string:
			held, _ := dst[key].(string)
			if chatFragmentFields[key] {
				dst[key] = held + value
			} else if value != "" || held == "" {
				// Later fragments may repeat an identity as empty text.
				dst[key] = value
			}
		case map[string]any:
			held, ok := dst[key].(map[string]any)
			if !ok {
				held = map[string]any{}
				dst[key] = held
			}
			mergeChatDelta(held, value)
		case []any:
			held, _ := dst[key].([]any)
			dst[key] = mergeChatArray(held, value)
		default:
			copyPresent(dst, map[string]any{key: value})
		}
	}
}

// mergeChatArray folds indexed fragments, such as tool calls, into the held
// entry with the same index and appends everything else. An entry that names a
// different id starts a new call, because some relays give every call index 0.
func mergeChatArray(held, fragments []any) []any {
	for _, fragment := range fragments {
		object, ok := fragment.(map[string]any)
		if !ok {
			held = append(held, fragment)
			continue
		}
		position := -1
		if _, indexed := object["index"].(json.Number); indexed {
			index := chatIndex(object, 0)
			for i, candidate := range slices.Backward(held) {
				if entry, ok := candidate.(map[string]any); ok && entry["index"] != nil && chatIndex(entry, -1) == index {
					position = i
					break
				}
			}
		}
		if position >= 0 {
			entry, _ := held[position].(map[string]any)
			oldID, _ := entry["id"].(string)
			newID, _ := object["id"].(string)
			if oldID == "" || newID == "" || oldID == newID {
				mergeChatDelta(entry, object)
				continue
			}
		}
		entry := map[string]any{}
		mergeChatDelta(entry, object)
		held = append(held, entry)
	}
	return held
}

// chatIndex reads a nonnegative index member, or returns fallback.
func chatIndex(object map[string]any, fallback int) int {
	if number, ok := object["index"].(json.Number); ok {
		if index, err := number.Int64(); err == nil && index >= 0 {
			return int(index)
		}
	}
	return fallback
}
