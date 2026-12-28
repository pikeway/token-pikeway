package openai

import (
	"encoding/json"
	"fmt"
	"unicode/utf16"
)

// turn_metadata.go encodes Codex turn metadata, a JSON object carried in an
// HTTP header and, on WebSockets, in the body that supplies this header.

// MarshalTurnMetadata encodes metadata as ASCII-only JSON. Workspace paths can
// hold any character, and raw bytes above 0x7e are not valid in a header.
func MarshalTurnMetadata(metadata map[string]any) ([]byte, error) {
	raw, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(raw))
	for _, r := range string(raw) {
		switch {
		case r < 0x7f:
			out = append(out, byte(r))
		case r <= 0xffff:
			out = fmt.Appendf(out, "\\u%04x", r)
		default:
			high, low := utf16.EncodeRune(r)
			out = fmt.Appendf(out, "\\u%04x\\u%04x", high, low)
		}
	}
	return out, nil
}
