package openai

import (
	"bytes"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// developer_guard.go inserts leading developer guard messages into raw
// Responses JSON request bodies without re-decoding existing items.
// Converted Claude Code bridges onto non-Codex Responses upstreams attach
// task-tracking guidance immediately after leading developer instructions while
// keeping the full conversation history intact.
//
// Operating on raw jsontext.Value slices preserves top-level field ordering,
// structured array outputs on function_call_output items, unmodeled Extra
// extensions, 64-bit integer precision, and invalid UTF-8 sequences that typed
// ResponsesInputItem round trips would discard or coerce. Duplicate injection
// is prevented by checking raw and decoded string tokens against caller-supplied
// guard markers before mutating the input array.

// responsesGuardItemHeader captures the string discriminators and raw content
// bytes needed to detect leading developer messages and existing guard markers.
type responsesGuardItemHeader struct {
	itemType   string         // item "type" field value
	role       string         // item "role" field value
	contentRaw jsontext.Value // raw "content" field value when present
}

// compatDeveloperGuardPart serializes the single input_text part inside an
// injected developer guard message.
type compatDeveloperGuardPart struct {
	Type string `json:"type"` // literal "input_text" content part discriminator
	Text string `json:"text"` // injected developer guard guidance text
}

// compatDeveloperGuardItem serializes an injected developer message item for
// Responses input arrays.
type compatDeveloperGuardItem struct {
	Type    string                     `json:"type"`    // literal "message" input item discriminator
	Role    string                     `json:"role"`    // literal "developer" role value
	Content []compatDeveloperGuardPart `json:"content"` // single-element input_text content array
}

// InsertResponsesLeadingDeveloperGuardBytes inserts a developer message carrying
// guardText immediately after the leading setup items in body's input array.
// IsResponsesSetupItem defines those items. Malformed JSON, empty guardText,
// absent or empty array input, or an existing item whose content contains any
// non-blank marker return body unchanged with false.
//
// Leading item detection trims string type and role fields so whitespace-padded
// developer messages stay ahead of the injected guard. Every other byte of body
// is kept, including order, spacing, and number spelling.
func InsertResponsesLeadingDeveloperGuardBytes(body []byte, guardText string, markers ...string) ([]byte, bool) {
	if len(body) == 0 || guardText == "" {
		return body, false
	}

	input, inputStart, ok := responsesInputSpan(body)
	if !ok {
		return body, false
	}
	insertAt, ok := responsesGuardOffset(input, markers)
	if !ok {
		return body, false
	}

	guard, err := jsonv2.Marshal(compatDeveloperGuardItem{
		Type: "message",
		Role: "developer",
		Content: []compatDeveloperGuardPart{{
			Type: "input_text",
			Text: guardText,
		}},
	}, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return body, false
	}
	// The input is not empty, so the guard needs exactly one comma: after it at
	// the start of the array, before it anywhere else.
	if insertAt == 1 {
		guard = append(guard, ',')
	} else {
		guard = append([]byte{','}, guard...)
	}
	return slices.Concat(body[:inputStart+insertAt], guard, body[inputStart+insertAt:]), true
}

// responsesInputSpan returns the raw "input" array of a request object and its
// offset in body. It reads the whole document, so a malformed body returns false.
func responsesInputSpan(body []byte) (jsontext.Value, int, bool) {
	dec := wirejson.NewDecoder(body)
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return nil, 0, false
	}
	var input jsontext.Value
	start := 0
	for dec.PeekKind() != '}' {
		key, err := dec.ReadToken()
		if err != nil {
			return nil, 0, false
		}
		isInput := key.String() == "input"
		value, err := dec.ReadValue()
		if err != nil {
			return nil, 0, false
		}
		if isInput {
			input, start = value, int(dec.InputOffset())-len(value)
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, 0, false
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, 0, false
	}
	return input, start, input.Kind() == '['
}

// responsesGuardOffset returns the offset in input right after the leading setup
// items. It returns false for an empty array and when an item already carries a
// marker.
func responsesGuardOffset(input jsontext.Value, markers []string) (int, bool) {
	dec := wirejson.NewDecoder(input)
	if _, err := dec.ReadToken(); err != nil || dec.PeekKind() == ']' {
		return 0, false
	}
	needles := make([][]byte, 0, len(markers))
	for _, marker := range markers {
		if marker = strings.TrimSpace(marker); marker != "" {
			needles = append(needles, []byte(marker))
		}
	}
	var unquoted []byte
	offset := int(dec.InputOffset())
	leading := true
	for dec.PeekKind() != ']' {
		item, err := dec.ReadValue()
		if err != nil {
			return 0, false
		}
		header := inspectResponsesGuardItem(item)
		var found bool
		if found, unquoted = rawContentContainsAny(header.contentRaw, needles, unquoted); found {
			return 0, false
		}
		if leading = leading && IsResponsesSetupItem(header.itemType, header.role); leading {
			offset = int(dec.InputOffset())
		}
	}
	return offset, true
}

// IsResponsesSetupItem reports whether an input item configures the request
// ahead of the conversation: a developer message, a tool declaration, or a
// configuration update. Moving other items in front of a configuration update
// would change which items it applies to.
func IsResponsesSetupItem(itemType, role string) bool {
	switch strings.TrimSpace(itemType) {
	case "message":
		return strings.TrimSpace(role) == "developer"
	case "additional_tools", "configuration_update":
		return true
	default:
		return false
	}
}

// inspectResponsesGuardItem reads top-level type, role, and raw content
// members from one raw Responses input item object. Non-object items or
// malformed JSON tokens return a zero-valued header without failing.
func inspectResponsesGuardItem(rawItem jsontext.Value) responsesGuardItemHeader {
	dec := wirejson.NewDecoder(rawItem)
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != '{' {
		return responsesGuardItemHeader{}
	}

	var hdr responsesGuardItemHeader
	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil {
			return responsesGuardItemHeader{}
		}
		key := keyTok.String()
		val, err := dec.ReadValue()
		if err != nil {
			return responsesGuardItemHeader{}
		}
		switch key {
		case "type":
			_ = jsonv2.Unmarshal(val, &hdr.itemType, jsontext.AllowInvalidUTF8(true))
		case "role":
			_ = jsonv2.Unmarshal(val, &hdr.role, jsontext.AllowInvalidUTF8(true))
		case "content":
			hdr.contentRaw = val
		}
	}
	return hdr
}

// rawContentContainsAny reports whether one of needles occurs in rawContent,
// either in its raw bytes or in a decoded string. Empty content has no match.
// The returned buffer replaces unquoted, so that one buffer serves every item.
func rawContentContainsAny(rawContent jsontext.Value, needles [][]byte, unquoted []byte) (bool, []byte) {
	if len(rawContent) == 0 || len(needles) == 0 {
		return false, unquoted
	}
	containsAny := func(text []byte) bool {
		return slices.ContainsFunc(needles, func(needle []byte) bool { return bytes.Contains(text, needle) })
	}
	if containsAny(rawContent) {
		return true, unquoted
	}
	dec := wirejson.NewDecoder(rawContent)
	for {
		if dec.PeekKind() != '"' {
			if _, err := dec.ReadToken(); err != nil {
				return false, unquoted
			}
			continue
		}
		literal, err := dec.ReadValue()
		if err != nil {
			return false, unquoted
		}
		// A string without escapes was already covered by the raw comparison.
		if bytes.IndexByte(literal, '\\') < 0 {
			continue
		}
		unquoted, _ = jsontext.AppendUnquote(unquoted[:0], literal)
		if containsAny(unquoted) {
			return true, unquoted
		}
	}
}
