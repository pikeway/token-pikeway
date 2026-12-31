package openai

import "strings"

// pikeway_header_validation.go preserves invalid header evidence through identity resolution.
// Only HTTP optional whitespace is removed after checking control bytes; CR/LF
// cannot become an accepted value by disappearing at a normalization boundary.

func pikewayCodexHeaderValue(raw string) string {
	for i := range len(raw) {
		if (raw[i] < ' ' && raw[i] != '\t') || raw[i] == 0x7f {
			return ""
		}
	}
	return strings.TrimSpace(raw)
}
