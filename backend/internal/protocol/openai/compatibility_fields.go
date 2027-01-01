package openai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// compatibility_fields.go normalizes Responses fields and Chat instructions
// for upstream preparation.
// OAuth-compatible request preparation accepts prompt as an input source when
// input is missing or null, then removes prompt and commands from the forwarded
// shape. Existing nonnull input takes precedence even when its content is empty.
//
// The map variant mutates the supplied object and retains the assigned prompt
// value's mutable sharing. The byte variant moves raw prompt JSON through
// field patches, returning the supplied body on any patch error rather than
// publishing its earlier edits. Other helpers normalize instructions and model
// fields under their own rules. Byte-oriented paths inspect fields without
// establishing full JSON validity, so callers validate request structure and
// keep model-selection policy outside these mechanical compatibility operations.
//
// Chat instruction edits retain the positions of the original field values.
// One output buffer holds the rewritten body, with tool history and all other
// untouched bytes copied directly from the input. A later provider attempt
// can still use the original history.

const (
	codexItemMetadataField     = "internal_chat_message_metadata_passthrough"
	promptCacheBreakpointField = "prompt_cache_breakpoint"
)

// chatFieldEdit replaces one original JSON field value with encoded bytes.
type chatFieldEdit struct {
	start int    // inclusive byte offset
	end   int    // exclusive byte offset
	value []byte // encoded replacement value
}

// NormalizeOpenAIOAuthResponsesCompatibilityFields moves a nonnil prompt value
// into missing or nil input before removing prompt and commands in place.
// Existing empty strings and slices still own input. Only a missing key or nil
// interface permits assignment, so a typed nil input can retain precedence.
//
// Nil maps return false; true reports removal of either supplied compatibility
// field, including a null prompt. Assigned maps or slices remain shared with
// references to the supplied prompt value. Callers copy the request and its
// mutable values when preparation needs an independently editable attempt.
func NormalizeOpenAIOAuthResponsesCompatibilityFields(reqBody map[string]any) bool {
	if reqBody == nil {
		return false
	}
	changed := false
	if prompt, exists := reqBody["prompt"]; exists {
		// Existing nonnil input owns the request even when it is empty.
		// Move prompt only into a missing or nil slot before dropping its
		// compatibility spelling.
		if input, hasInput := reqBody["input"]; !hasInput || input == nil {
			if prompt != nil {
				reqBody["input"] = prompt
			}
		}
		delete(reqBody, "prompt")
		changed = true
	}
	// Drop commands even when no prompt was supplied; this compatibility
	// cleanup runs independently of which field supplied the forwarded input.
	if _, exists := reqBody["commands"]; exists {
		delete(reqBody, "commands")
		changed = true
	}
	if _, exists := reqBody[promptCacheBreakpointField]; exists {
		delete(reqBody, promptCacheBreakpointField)
		changed = true
	}
	// Codex can attach a private metadata field to input items, and clients set
	// cache breakpoints on items and their parts; ChatGPT refuses both.
	drop := func(raw any, fields ...string) map[string]any {
		object, _ := raw.(map[string]any)
		for _, field := range fields {
			if _, exists := object[field]; exists {
				delete(object, field)
				changed = true
			}
		}
		return object
	}
	input, _ := reqBody["input"].([]any)
	for _, raw := range input {
		item := drop(raw, codexItemMetadataField, promptCacheBreakpointField)
		for _, member := range []string{"content", "output"} {
			parts, _ := item[member].([]any)
			for _, part := range parts {
				drop(part, promptCacheBreakpointField)
			}
		}
	}
	return changed
}

// StripInputCacheBreakpoints removes cache breakpoints from input items and
// their content and output parts and reports whether any was found.
func StripInputCacheBreakpoints(body []byte) ([]byte, bool, error) {
	return stripInputFields(body, promptCacheBreakpointField)
}

// stripInputFields removes itemFields from input items and cache breakpoints
// from their content and output parts. Changed items are edited on their own and the body
// is rebuilt once, so a long history is not copied for every message.
func stripInputFields(body []byte, itemFields ...string) ([]byte, bool, error) {
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return body, false, nil
	}
	changed := false
	var stripErr error
	strip := func(raw, field string) string {
		if stripErr != nil || !gjson.Get(raw, field).Exists() {
			return raw
		}
		next, err := sjson.Delete(raw, field)
		if err != nil {
			stripErr = err
			return raw
		}
		changed = true
		return next
	}
	var out bytes.Buffer
	_ = out.WriteByte('[')
	for i, item := range input.Array() {
		raw := item.Raw
		if item.IsObject() {
			for _, field := range itemFields {
				raw = strip(raw, field)
			}
			for _, member := range []string{"content", "output"} {
				parts := gjson.Get(raw, member)
				if !parts.IsArray() {
					continue
				}
				for n, part := range parts.Array() {
					if part.IsObject() && part.Get(promptCacheBreakpointField).Exists() {
						raw = strip(raw, fmt.Sprintf("%s.%d.%s", member, n, promptCacheBreakpointField))
					}
				}
			}
		}
		if i > 0 {
			_ = out.WriteByte(',')
		}
		_, _ = out.WriteString(raw)
	}
	_ = out.WriteByte(']')
	if stripErr != nil {
		return body, false, stripErr
	}
	if !changed {
		return body, false, nil
	}
	next, err := sjson.SetRawBytes(body, "input", out.Bytes())
	if err != nil {
		return body, false, err
	}
	return next, true, nil
}

// NormalizeOpenAIOAuthResponsesCompatibilityBody moves nonnull raw prompt JSON
// into missing or null input, then deletes prompt and commands. Empty bodies or
// absent compatibility fields return the supplied bytes and false. A private
// Codex metadata field and cache breakpoints are deleted from the input too.
//
// A successful edit reports true, including removal of a null prompt whose
// value was not moved. Any field-patch error returns the supplied body and false
// with the error, discarding earlier intermediate bytes. Raw field insertion
// avoids numeric decoding of the moved value; callers establish complete JSON
// validity and provide any required model or conversation fields separately.
func NormalizeOpenAIOAuthResponsesCompatibilityBody(body []byte) ([]byte, bool, error) {
	if len(body) == 0 {
		return body, false, nil
	}
	normalized := body
	changed := false
	root := wirejson.ParseView(normalized)
	prompt := root.Get("prompt")
	if prompt.Exists() {
		input := root.Get("input")
		if prompt.Type != gjson.Null && (!input.Exists() || input.Type == gjson.Null) {
			// Moving Raw retains the prompt's encoded numeric values and object
			// fields while existing nonnull input remains authoritative over
			// this alternate request spelling.
			next, err := sjson.SetRawBytes(normalized, "input", []byte(prompt.Raw))
			if err != nil {
				return body, false, fmt.Errorf("normalize oauth responses prompt: %w", err)
			}
			normalized = next
		}
		next, err := sjson.DeleteBytes(normalized, "prompt")
		if err != nil {
			return body, false, fmt.Errorf("normalize oauth responses delete prompt: %w", err)
		}
		normalized = next
		root = wirejson.ParseView(normalized)
		changed = true
	}
	// Commands removal also applies when prompt was absent or input was
	// already authoritative, so that cleanup does not depend on moving prompt.
	if root.Get("commands").Exists() {
		next, err := sjson.DeleteBytes(normalized, "commands")
		if err != nil {
			return body, false, fmt.Errorf("normalize oauth responses delete commands: %w", err)
		}
		normalized = next
		changed = true
	}
	hasBreakpoint := bytes.Contains(normalized, []byte(promptCacheBreakpointField))
	if hasBreakpoint && gjson.GetBytes(normalized, promptCacheBreakpointField).Exists() {
		next, err := sjson.DeleteBytes(normalized, promptCacheBreakpointField)
		if err != nil {
			return body, false, fmt.Errorf("normalize oauth responses delete cache breakpoint: %w", err)
		}
		normalized = next
		changed = true
	}
	if hasBreakpoint || bytes.Contains(normalized, []byte(codexItemMetadataField)) {
		next, inputChanged, err := stripInputFields(normalized, codexItemMetadataField, promptCacheBreakpointField)
		if err != nil {
			return body, false, fmt.Errorf("normalize oauth input fields: %w", err)
		}
		normalized = next
		changed = changed || inputChanged
	}
	return normalized, changed, nil
}

// OpenAIResponsesToolCallIDPrefix returns ctc for custom-call items and tsc
// for tool-search items after trimming the type label. Other types return the
// generic fc prefix, including function calls and unknown labels.
func OpenAIResponsesToolCallIDPrefix(itemType string) string {
	switch strings.TrimSpace(itemType) {
	case "custom_tool_call", "custom_tool_call_output":
		return "ctc"
	case "tool_search_call", "tool_search_output":
		return "tsc"
	default:
		// Types outside the custom and tool-search families use the generic
		// function-call prefix, giving ID-formatting callers a discriminator
		// even for an unrecognized item label.
		return "fc"
	}
}

// EnsureCodexInstructionsField establishes a string instructions field in a
// mutable request map, retaining an existing string. Nil maps do nothing;
// missing, nil, and nonstring values become an empty string for
// Codex-compatible preparation.
func EnsureCodexInstructionsField(reqBody map[string]any) {
	if reqBody == nil {
		return
	}
	if value, ok := reqBody["instructions"]; !ok || value == nil {
		reqBody["instructions"] = ""
		return
	}
	if _, ok := reqBody["instructions"].(string); !ok {
		// Codex-compatible preparation expects instructions as text. Replace
		// another Go representation with empty text so later request
		// construction receives the expected field type.
		reqBody["instructions"] = ""
	}
}

// ReplaceModelInBody writes newModel as the top-level model through a JSON
// field patch. Empty bodies, an extracted model whose String equals newModel,
// or failed writes retain the supplied bytes. Complete JSON and model-type
// validation belong to the caller.
func ReplaceModelInBody(body []byte, newModel string) []byte {
	if len(body) == 0 {
		return body
	}
	if current := wirejson.ParseView(body).Get("model"); current.Exists() && current.String() == newModel {
		return body
	}
	newBody, err := sjson.SetBytes(body, "model", newModel)
	if err != nil {
		// A failed model patch cannot supply the requested mapping. Return the
		// supplied bytes so the caller retains its request for validation
		// or another preparation decision.
		return body
	}
	return newBody
}

// RequestModel returns the model named in a JSON request body, or an empty
// string when the body names none.
func RequestModel(body []byte) string {
	return wirejson.ParseView(body).Get("model").String()
}

// NormalizeChatDeveloperMessages converts developer instructions into system
// messages for Chat destinations that accept system instructions as strings.
// String content retains its original encoding, while text parts become one
// string separated by blank lines. Unsupported content shapes remain available
// for the destination to validate.
//
// Edits follow source offsets even when content appears before role. The
// function copies unchanged spans directly into one output buffer so unrelated
// fields retain their wire representation and the original body remains
// available for another provider attempt. A body with no edits is returned
// as supplied. Invalid edit positions return the original body with an error.
func NormalizeChatDeveloperMessages(body []byte) ([]byte, error) {
	messages := wirejson.ParseView(body).Get("messages")
	if !messages.IsArray() {
		return body, nil
	}

	systemRole := []byte(`"system"`)
	var edits []chatFieldEdit
	messages.ForEach(func(_, message gjson.Result) bool {
		role := message.Get("role")
		if role.String() != "developer" {
			return true
		}
		content := message.Get("content")
		text, ok := chatDeveloperText(content)
		if !ok {
			return true
		}

		roleEdit := chatFieldEdit{start: role.Index, end: role.Index + len(role.Raw), value: systemRole}
		// Scalar content already has the required wire shape, so changing the role
		// preserves its original JSON string encoding as well as its text.
		if !content.IsArray() {
			edits = append(edits, roleEdit)
			return true
		}

		// Text parts require a JSON string for the destination's system message.
		// Marshaling a plain string cannot return an encoding error.
		encodedText, _ := json.Marshal(text)
		contentEdit := chatFieldEdit{start: content.Index, end: content.Index + len(content.Raw), value: encodedText}
		// JSON object fields can arrive in either order. Appending the earlier edit
		// first lets the final copy advance through the original request once.
		if contentEdit.start < roleEdit.start {
			edits = append(edits, contentEdit, roleEdit)
			return true
		}
		edits = append(edits, roleEdit, contentEdit)
		return true
	})
	if len(edits) == 0 {
		return body, nil
	}

	// Check the source spans before allocating output, and size the buffer for
	// the final encoded values so appending the spans never grows the buffer.
	size := len(body)
	cursor := 0
	for _, edit := range edits {
		if edit.start < cursor || edit.end <= edit.start || edit.end > len(body) {
			return body, fmt.Errorf("invalid Chat developer message edit at byte %d", edit.start)
		}
		size += len(edit.value) - (edit.end - edit.start)
		cursor = edit.end
	}

	normalized := make([]byte, 0, size)
	cursor = 0
	for _, edit := range edits {
		normalized = append(normalized, body[cursor:edit.start]...)
		normalized = append(normalized, edit.value...)
		cursor = edit.end
	}
	normalized = append(normalized, body[cursor:]...)
	return normalized, nil
}

// chatDeveloperText reads scalar instructions or joins an array of text parts
// in order. It reports false for other content shapes or malformed parts so
// normalization can preserve the original message for upstream validation.
func chatDeveloperText(content gjson.Result) (string, bool) {
	if content.Type == gjson.String {
		return content.Str, true
	}
	if !content.IsArray() {
		return "", false
	}

	var texts []string
	for _, part := range content.Array() {
		text := part.Get("text")
		if part.Get("type").String() != "text" || text.Type != gjson.String {
			return "", false
		}
		texts = append(texts, text.Str)
	}
	// Separate adjacent parts with blank lines so their boundary survives the
	// conversion to a single string, including when the parts lack whitespace.
	return strings.Join(texts, "\n\n"), true
}
