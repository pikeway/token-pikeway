package pikewaycalls

import "strings"

// marks.go finds where a written call begins in streamed text. A mark can be cut
// anywhere, so the end of the text is held back while it can still become one.

// maxMark bounds a mark that is still being written.
const maxMark = 64

// fixedMarks open calls of Hermes, Qwen, GLM, Claude, and MiniMax models.
var fixedMarks = []string{"<tool_call>", "<function_calls>", "<invoke name="}

// Finder follows the text of one reply. Text inside a code block or after a
// backtick talks about calls and never begins one.
type Finder struct {
	fence bool   // inside a ``` block
	ticks int    // backticks at the end of the text so far
	last  string // text before the next piece that is still held back
}

// Next takes the next piece of text. Text before a call is returned at once. Once
// call is not empty it holds everything from the mark on, and the caller collects
// the rest of the text itself.
func (f *Finder) Next(piece string) (text, call string) {
	s := f.last + piece
	f.last = ""
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '`':
			if f.ticks++; f.ticks == 3 {
				f.fence, f.ticks = !f.fence, 0
			}
			continue
		case '<':
			if f.fence || f.ticks > 0 {
				break
			}
			switch full, partial := mark(s[i:]); {
			case full:
				return s[:i], s[i:]
			case partial && len(s)-i <= maxMark:
				f.last = s[i:]
				return s[:i], ""
			}
		}
		f.ticks = 0
	}
	return s, ""
}

// Rest returns the text that was held back and ends the search for its mark.
func (f *Finder) Rest() string {
	rest := f.last
	f.last = ""
	return rest
}

// mark reports whether s, which starts with '<', begins with a mark, or can still
// become one.
func mark(s string) (full, partial bool) {
	for _, m := range fixedMarks {
		if strings.HasPrefix(s, m) {
			return true, false
		}
		partial = partial || strings.HasPrefix(m, s)
	}
	full, more := dsmlMark(s)
	if full {
		return true, false
	}
	partial = partial || more
	full, more = namespacedMark(s)
	return full, !full && (partial || more)
}

// dsmlMark reads DeepSeek's <｜DSML｜. The model varies the number of pipes, their
// width, and the spaces between them.
func dsmlMark(s string) (full, partial bool) {
	rest := strings.TrimLeft(s[1:], " \t\r\n|｜")
	if !strings.ContainsAny(s[1:len(s)-len(rest)], "|｜") {
		return false, rest == ""
	}
	return strings.HasPrefix(rest, "DSML"), strings.HasPrefix("DSML", rest)
}

// namespacedMark reads tags such as <minimax:tool_call> and <atem:invoke name=…>.
func namespacedMark(s string) (full, partial bool) {
	name := s[1:]
	end := strings.IndexFunc(name, func(c rune) bool {
		return c != '_' && c != '-' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9')
	})
	switch {
	case end < 0:
		return false, len(name) <= 32
	case end == 0 || end > 32 || name[end] != ':':
		return false, false
	}
	tag := name[end+1:]
	for _, m := range []string{"function_calls>", "tool_call>", "invoke name="} {
		if strings.HasPrefix(tag, m) {
			return true, false
		}
		partial = partial || strings.HasPrefix(m, tag)
	}
	return false, partial
}
