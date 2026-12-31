package wirejson

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/tidwall/gjson"
)

// span_edit.go builds non-overlapping byte replacements from borrowed JSON
// nodes and applies them in one linear pass over the original body.

// SpanEdit replaces body[start:end], verified against originalRaw, with replacement.
type SpanEdit struct {
	start       int
	end         int
	originalRaw string
	replacement string
}

// NewSpanEdit binds a borrowed gjson node to a replacement string. Computed
// results with a non-positive index or empty raw span are rejected.
func NewSpanEdit(target gjson.Result, replacement string) (SpanEdit, bool) {
	if target.Index <= 0 || target.Raw == "" {
		return SpanEdit{}, false
	}
	return SpanEdit{
		start:       target.Index,
		end:         target.Index + len(target.Raw),
		originalRaw: target.Raw,
		replacement: replacement,
	}, true
}

// ApplySpanEdits splices non-overlapping edits into a fresh buffer in one pass.
// It never mutates body and returns (nil, false) when spans overlap or no longer
// match body; an empty edit list returns body unchanged with true.
func ApplySpanEdits(body []byte, edits []SpanEdit) ([]byte, bool) {
	if len(edits) == 0 {
		return body, true
	}
	compareStart := func(a, b SpanEdit) int { return cmp.Compare(a.start, b.start) }
	if !slices.IsSortedFunc(edits, compareStart) {
		slices.SortFunc(edits, compareStart)
	}
	newLen := len(body)
	last := 0
	for _, edit := range edits {
		spanLen := edit.end - edit.start
		if edit.start <= 0 || edit.start < last || edit.end > len(body) ||
			spanLen != len(edit.originalRaw) || string(body[edit.start:edit.end]) != edit.originalRaw {
			return nil, false
		}
		newLen += len(edit.replacement) - spanLen
		last = edit.end
	}
	if newLen < 0 {
		return nil, false
	}
	out := make([]byte, 0, newLen)
	last = 0
	for _, edit := range edits {
		out = append(out, body[last:edit.start]...)
		out = append(out, edit.replacement...)
		last = edit.end
	}
	out = append(out, body[last:]...)
	return out, true
}

// EncodeJSONStringRaw encodes a string with the exact spelling used by
// sjson.Set: printable ASCII without quotes or backslashes is wrapped directly
// and all other strings use standard JSON marshaling.
func EncodeJSONStringRaw(s string) string {
	for i := range len(s) {
		if s[i] < ' ' || s[i] > 0x7f || s[i] == '"' || s[i] == '\\' {
			encoded, err := json.Marshal(s)
			if err != nil {
				return `""`
			}
			return string(encoded)
		}
	}
	out := make([]byte, 0, len(s)+2)
	out = append(out, '"')
	out = append(out, s...)
	return string(append(out, '"'))
}
