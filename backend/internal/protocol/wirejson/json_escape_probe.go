package wirejson

import "bytes"

// json_escape_probe.go screens JSON escape sequences so plain ASCII keyword
// probes only fall back to structural scans when an escape can spell them.

// MayEscapePlainASCII reports whether body contains a \u escape spelling a
// printable ASCII character that encoders do not ordinarily escape. Control
// characters, HTML-safe escapes, quote, backslash and non-ASCII escapes are
// skipped; malformed or truncated escapes return true conservatively.
func MayEscapePlainASCII(body []byte) bool {
	for i := 0; ; {
		j := bytes.IndexByte(body[i:], '\\')
		if j < 0 {
			return false
		}
		next := i + j + 1
		if next >= len(body) {
			return true
		}
		if body[next] != 'u' {
			i = next + 1
			continue
		}
		if next+5 > len(body) {
			return true
		}
		r, ok := parseEscapeHex4(body[next+1 : next+5])
		if !ok || escapeHidesPlainASCII(r) {
			return true
		}
		i = next + 5
	}
}

func parseEscapeHex4(b []byte) (rune, bool) {
	var r rune
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

func escapeHidesPlainASCII(r rune) bool {
	if r < 0x20 || r >= 0x7f {
		return false
	}
	switch r {
	case '"', '\\', '<', '>', '&', '\'':
		return false
	}
	return true
}
