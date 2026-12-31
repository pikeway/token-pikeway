package openai

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// jsonNoDupScanner validates JSON syntax and duplicate keys in one pass while
// skipping large string payloads through bytes.IndexByte rather than buffering
// whole values in a token decoder.
type jsonNoDupScanner struct {
	data       []byte
	pos        int
	rootObject bool
}

// request_raw_input.go validates strict JSON objects for raw input splicing and
// assembles rebuilt input arrays in one exact-size allocation.
// Raw splicing preserves untouched base64 image items byte-for-byte without
// decoding them through interface maps. Callers use it only after confirming
// body is a complete UTF-8 JSON object with no duplicate member names anywhere,
// so gjson's first-match view and encoding/json map decoding agree.

// validRawSpliceObject reports whether body is one complete JSON object with
// valid UTF-8 and no duplicate decoded member names at any nesting depth.
func validRawSpliceObject(body []byte) bool {
	if len(body) == 0 || !utf8.Valid(body) {
		return false
	}
	v := jsonNoDupScanner{data: body}
	v.skipSpace()
	if !v.scanValue(0) {
		return false
	}
	v.skipSpace()
	return v.pos == len(body) && v.rootObject
}

func (s *jsonNoDupScanner) skipSpace() {
	for s.pos < len(s.data) {
		switch s.data[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return
		}
	}
}

// scanString scans one string token starting at s.pos and returns the byte
// span of its raw token including surrounding quotes.
func (s *jsonNoDupScanner) scanString() (start, end int, ok bool) {
	if s.pos >= len(s.data) || s.data[s.pos] != '"' {
		return 0, 0, false
	}
	start = s.pos
	i := bytes.IndexByte(s.data[s.pos+1:], '"')
	if i < 0 {
		return 0, 0, false
	}
	closeQuote := s.pos + 1 + i
	interior := s.data[s.pos+1 : closeQuote]
	if bytes.IndexByte(interior, '\\') < 0 {
		if hasControlByte(interior) {
			return 0, 0, false
		}
		s.pos = closeQuote + 1
		return start, s.pos, true
	}
	return s.scanEscapedString(start)
}

// scanEscapedString validates escape sequences and control bytes for a string
// containing backslashes, starting at the opening quote.
func (s *jsonNoDupScanner) scanEscapedString(start int) (int, int, bool) {
	for i := start + 1; i < len(s.data); {
		c := s.data[i]
		if c == '"' {
			s.pos = i + 1
			return start, s.pos, true
		}
		if c < 0x20 {
			return 0, 0, false
		}
		if c != '\\' {
			i++
			continue
		}
		i++
		if i >= len(s.data) {
			return 0, 0, false
		}
		switch s.data[i] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i++
		case 'u':
			if i+4 >= len(s.data) {
				return 0, 0, false
			}
			for k := 1; k <= 4; k++ {
				h := s.data[i+k]
				if !isHexDigit(h) {
					return 0, 0, false
				}
			}
			i += 5
		default:
			return 0, 0, false
		}
	}
	return 0, 0, false
}

func hasControlByte(b []byte) bool {
	for _, c := range b {
		if c < 0x20 {
			return true
		}
	}
	return false
}

func (s *jsonNoDupScanner) scanValue(depth int) bool {
	if depth > 10000 {
		return false
	}
	s.skipSpace()
	if s.pos >= len(s.data) {
		return false
	}
	switch s.data[s.pos] {
	case '"':
		_, _, ok := s.scanString()
		return ok
	case '{':
		if depth == 0 {
			s.rootObject = true
		}
		s.pos++
		s.skipSpace()
		if s.pos < len(s.data) && s.data[s.pos] == '}' {
			s.pos++
			return true
		}
		var seen map[string]struct{}
		for {
			s.skipSpace()
			ks, ke, ok := s.scanString()
			if !ok {
				return false
			}
			var keyStr string
			if err := json.Unmarshal(s.data[ks:ke], &keyStr); err != nil {
				return false
			}
			if seen == nil {
				seen = make(map[string]struct{}, 4)
			}
			if _, dup := seen[keyStr]; dup {
				return false
			}
			seen[keyStr] = struct{}{}
			s.skipSpace()
			if s.pos >= len(s.data) || s.data[s.pos] != ':' {
				return false
			}
			s.pos++
			if !s.scanValue(depth + 1) {
				return false
			}
			s.skipSpace()
			if s.pos >= len(s.data) {
				return false
			}
			if s.data[s.pos] == '}' {
				s.pos++
				return true
			}
			if s.data[s.pos] != ',' {
				return false
			}
			s.pos++
		}
	case '[':
		s.pos++
		s.skipSpace()
		if s.pos < len(s.data) && s.data[s.pos] == ']' {
			s.pos++
			return true
		}
		for {
			if !s.scanValue(depth + 1) {
				return false
			}
			s.skipSpace()
			if s.pos >= len(s.data) {
				return false
			}
			if s.data[s.pos] == ']' {
				s.pos++
				return true
			}
			if s.data[s.pos] != ',' {
				return false
			}
			s.pos++
		}
	case 't':
		if s.pos+4 <= len(s.data) && string(s.data[s.pos:s.pos+4]) == "true" {
			s.pos += 4
			return true
		}
	case 'f':
		if s.pos+5 <= len(s.data) && string(s.data[s.pos:s.pos+5]) == "false" {
			s.pos += 5
			return true
		}
	case 'n':
		if s.pos+4 <= len(s.data) && string(s.data[s.pos:s.pos+4]) == "null" {
			s.pos += 4
			return true
		}
	default:
		return s.scanNumber()
	}
	return false
}

func isHexDigit(h byte) bool {
	return h >= '0' && h <= '9' || h >= 'a' && h <= 'f' || h >= 'A' && h <= 'F'
}

func (s *jsonNoDupScanner) scanNumber() bool {
	start := s.pos
	if s.pos < len(s.data) && s.data[s.pos] == '-' {
		s.pos++
	}
	if s.pos >= len(s.data) || s.data[s.pos] < '0' || s.data[s.pos] > '9' {
		return false
	}
	if s.data[s.pos] == '0' {
		s.pos++
	} else {
		for s.pos < len(s.data) && s.data[s.pos] >= '0' && s.data[s.pos] <= '9' {
			s.pos++
		}
	}
	if s.pos < len(s.data) && s.data[s.pos] == '.' {
		s.pos++
		digits := s.pos
		for s.pos < len(s.data) && s.data[s.pos] >= '0' && s.data[s.pos] <= '9' {
			s.pos++
		}
		if s.pos == digits {
			return false
		}
	}
	if s.pos < len(s.data) && (s.data[s.pos] == 'e' || s.data[s.pos] == 'E') {
		s.pos++
		if s.pos < len(s.data) && (s.data[s.pos] == '+' || s.data[s.pos] == '-') {
			s.pos++
		}
		digits := s.pos
		for s.pos < len(s.data) && s.data[s.pos] >= '0' && s.data[s.pos] <= '9' {
			s.pos++
		}
		if s.pos == digits {
			return false
		}
	}
	return s.pos > start
}

// replaceOpenAIRawInput replaces the input array value span of body with items
// in one exact-capacity allocation while keeping surrounding bytes verbatim.
func replaceOpenAIRawInput(body []byte, input gjson.Result, items []string) []byte {
	arraySize := 2
	size := len(body) - len(input.Raw) + arraySize
	for index, item := range items {
		size += len(item)
		arraySize += len(item)
		if index > 0 {
			size++
			arraySize++
		}
	}
	if input.Index < 0 || input.Raw == "" || input.Index+len(input.Raw) > len(body) {
		rebuilt := make([]byte, 0, arraySize)
		rebuilt = append(rebuilt, '[')
		for index, item := range items {
			if index > 0 {
				rebuilt = append(rebuilt, ',')
			}
			rebuilt = append(rebuilt, item...)
		}
		rebuilt = append(rebuilt, ']')
		if out, err := sjson.SetRawBytes(body, "input", rebuilt); err == nil {
			return out
		}
	}
	result := make([]byte, 0, size)
	result = append(result, body[:input.Index]...)
	result = append(result, '[')
	for index, item := range items {
		if index > 0 {
			result = append(result, ',')
		}
		result = append(result, item...)
	}
	result = append(result, ']')
	return append(result, body[input.Index+len(input.Raw):]...)
}
