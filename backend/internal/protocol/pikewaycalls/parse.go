package pikewaycalls

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strings"
)

// parse.go reads the calls of a text that begins with a mark. It is all or
// nothing: every block must name an offered tool and have readable arguments,
// otherwise the caller shows the text as it came. A command that runs wrongly is
// worse than markup that runs nothing.
//
// Text before, between, or after the blocks also means no call. A model that
// explains or quotes a call, perhaps from a web page it was asked about, goes on
// writing; one that wants the tool stops there.

const (
	// tagPrefix is what precedes a tag name: DeepSeek's DSML pipes, a namespace, or nothing.
	tagPrefix = `(?:[|｜][\s|｜]*DSML[\s|｜]*|[A-Za-z_][\w-]*:)?`
	// maxCalls bounds the calls of one reply.
	maxCalls = 128
)

var (
	invokeOpen  = regexp.MustCompile(`<\s*` + tagPrefix + `invoke\b[^<>]*?\bname\s*=\s*(?:"([^"]+)"|'([^']+)')[^<>]*>`)
	invokeClose = regexp.MustCompile(`<\s*/\s*` + tagPrefix + `invoke\s*>`)
	parameter   = regexp.MustCompile(`(?s)<\s*` + tagPrefix + `parameter\b([^<>]*?)\bname\s*=\s*(?:"([^"]+)"|'([^']+)')([^<>]*)>(.*?)<\s*/\s*` + tagPrefix + `parameter\s*>`)
	stringType  = regexp.MustCompile(`string\s*=\s*["']true["']`)
	leftoverTag = regexp.MustCompile(`<\s*/?\s*(?:[|｜][\s|｜]*DSML[^<>]*|(?:[A-Za-z_][\w-]*:)?(?:invoke|parameter|function_calls|tool_calls?)\b[^<>]*)>`)
	cutTag      = regexp.MustCompile(`</?[^<>]{0,64}$`)
	// closingJunk is what GLM leaves between the JSON of a call and its close.
	closingJunk = regexp.MustCompile("^[\\s}\\]\"'>]*</tool_call>")

	glmName      = regexp.MustCompile(`^\s*([^\s<>{}"]+)\s*`)
	glmPair      = regexp.MustCompile(`(?s)^\s*<arg_key>(.*?)</arg_key>\s*<arg_value>(.*?)</arg_value>`)
	hybridName   = regexp.MustCompile(`^\s*\{\s*"name"\s*:\s*"([^"]+)"\s*\}?\s*>?`)
	hybridOpen   = regexp.MustCompile(`^\s*<parameter(?:\s+name\s*=\s*"([^"]+)"|=([^\s>]+))\s*>`)
	hybridBorder = regexp.MustCompile(`</parameter>|<parameter|</?tool_call>`)
)

// Call is one tool call read from text.
type Call struct {
	Name      string // offered tool
	Arguments string // JSON object
}

// Parse reads the calls in s, which begins with a mark. A false result means that
// s is not made of calls to offered tools only. No calls and a true result mean
// that s holds tags and nothing else.
func Parse(s string, offered map[string]bool) (calls []Call, ok bool) {
	for s != "" && len(calls) < maxCalls {
		block, invoke := strings.Index(s, "<tool_call>"), invokeOpen.FindStringSubmatchIndex(s)
		next := len(s)
		if block >= 0 {
			next = block
		}
		if invoke != nil {
			next = min(next, invoke[0])
		}
		if !onlyTags(s[:next]) {
			return nil, false
		}
		if next == len(s) {
			break
		}
		if next == block {
			body := s[block+len("<tool_call>"):]
			if t := strings.TrimLeft(body, " \t\r\n"); t == "" || t[0] == '<' {
				s = t // an opener around DeepSeek's own tags
				continue
			}
			call, rest, ok := readBlock(body, offered)
			if !ok {
				return nil, false
			}
			calls, s = append(calls, call), rest
			continue
		}
		call, rest, ok := readInvoke(s, invoke, offered)
		if !ok {
			return nil, false
		}
		calls, s = append(calls, call), rest
	}
	if !onlyTags(s) {
		return nil, false
	}
	return calls, true
}

// Repeats reports whether s holds only tags, or calls of the named tool. A model
// that made a call may write it out as well, and it must not run twice.
func Repeats(s, tool string) bool {
	calls, ok := Parse(s, map[string]bool{tool: true})
	return ok && (len(calls) > 0 || onlyTags(s))
}

// onlyTags reports text without anything but call markup and spaces.
func onlyTags(s string) bool {
	s = leftoverTag.ReplaceAllString(s, "")
	return strings.TrimSpace(cutTag.ReplaceAllString(s, "")) == ""
}

// readBlock reads what follows <tool_call> in one of three forms.
func readBlock(s string, offered map[string]bool) (Call, string, bool) {
	if call, rest, ok := readHybrid(s, offered); ok {
		return call, rest, true
	}
	if call, rest, ok := readJSON(s, offered); ok {
		return call, rest, true
	}
	return readGLM(s, offered)
}

// readJSON reads {"name": …, "arguments": …}. Text right behind the object before
// a close means that an unescaped quote ended it early: no call, rather than a
// command cut in half.
func readJSON(s string, offered map[string]bool) (Call, string, bool) {
	lead := len(s) - len(strings.TrimLeft(s, " \t\r\n"))
	if !strings.HasPrefix(s[lead:], "{") {
		return Call{}, "", false
	}
	text, added := escapeControls(s[lead:])
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value struct {
		Name       string          `json:"name"`
		Arguments  json.RawMessage `json:"arguments"`
		Parameters json.RawMessage `json:"parameters"`
		Input      json.RawMessage `json:"input"`
	}
	if decoder.Decode(&value) != nil || !offered[value.Name] {
		return Call{}, "", false
	}
	raw := value.Arguments
	for _, other := range []json.RawMessage{value.Parameters, value.Input} {
		if len(raw) == 0 {
			raw = other
		}
	}
	arguments, ok := objectOf(raw)
	if !ok {
		return Call{}, "", false
	}
	end := int(decoder.InputOffset())
	before, _ := slices.BinarySearch(added, end) // backslashes that s does not have
	rest := s[lead+end-before:]
	if junk := closingJunk.FindString(rest); junk != "" {
		rest = rest[len(junk):]
	} else if t := strings.TrimLeft(rest, " \t\r\n"); t != "" && t[0] != '<' && strings.Contains(rest, "</tool_call>") {
		return Call{}, "", false
	}
	return Call{value.Name, arguments}, rest, true
}

// readHybrid reads a name in JSON followed by parameter tags, which DeepSeek
// mixes. Closes are often missing.
func readHybrid(s string, offered map[string]bool) (Call, string, bool) {
	head := hybridName.FindStringSubmatchIndex(s)
	if head == nil || !offered[s[head[2]:head[3]]] {
		return Call{}, "", false
	}
	name, rest := s[head[2]:head[3]], s[head[1]:]
	arguments := map[string]any{}
	for {
		open := hybridOpen.FindStringSubmatch(rest)
		if open == nil {
			break
		}
		rest = rest[len(open[0]):]
		value, after := rest, ""
		if border := hybridBorder.FindStringIndex(rest); border != nil {
			value, after = rest[:border[0]], rest[border[0]:]
			after = strings.TrimPrefix(after, "</parameter>")
		}
		arguments[open[1]+open[2]] = valueOf(strings.Trim(value, "\r\n"))
		rest = after
	}
	if len(arguments) == 0 {
		return Call{}, "", false
	}
	return Call{name, marshal(arguments)}, trimClose(rest), true
}

// readGLM reads a bare name followed by <arg_key> and <arg_value> pairs.
func readGLM(s string, offered map[string]bool) (Call, string, bool) {
	head := glmName.FindStringSubmatchIndex(s)
	if head == nil || !offered[s[head[2]:head[3]]] {
		return Call{}, "", false
	}
	name, rest := s[head[2]:head[3]], s[head[1]:]
	arguments := map[string]any{}
	for {
		pair := glmPair.FindStringSubmatch(rest)
		if pair == nil {
			break
		}
		arguments[strings.TrimSpace(pair[1])] = valueOf(pair[2])
		rest = rest[len(pair[0]):]
	}
	t := strings.TrimLeft(rest, " \t\r\n")
	if t != "" && !strings.HasPrefix(t, "</tool_call>") && !strings.HasPrefix(t, "<tool_call>") {
		return Call{}, "", false
	}
	return Call{name, marshal(arguments)}, trimClose(rest), true
}

// readInvoke reads <invoke name="…"> with parameter tags. DeepSeek's API can drop
// the closing tag, so an invoke ends at the next one or at the end of the text.
func readInvoke(s string, open []int, offered map[string]bool) (Call, string, bool) {
	group := open[2:4]
	if group[0] < 0 {
		group = open[4:6]
	}
	name, body := s[group[0]:group[1]], s[open[1]:]
	for _, prefix := range []string{"functions.", "default_api:", "tools."} {
		if short, ok := strings.CutPrefix(name, prefix); ok && !offered[name] && offered[short] {
			name = short
		}
	}
	if !offered[name] {
		return Call{}, "", false
	}
	rest, closed := "", false
	if end := invokeClose.FindStringIndex(body); end != nil {
		body, rest, closed = body[:end[0]], body[end[1]:], true
	}
	if next := invokeOpen.FindStringIndex(body); next != nil {
		body, rest, closed = body[:next[0]], body[next[0]:]+rest, false
	}
	arguments := map[string]any{}
	for _, p := range parameter.FindAllStringSubmatch(body, -1) {
		if value := p[5]; stringType.MatchString(p[1] + p[4]) {
			arguments[p[2]+p[3]] = value
		} else {
			arguments[p[2]+p[3]] = valueOf(value)
		}
	}
	// A parameter without its close was cut off, and so was the command in it.
	if left := parameter.ReplaceAllString(body, ""); !onlyTags(left) || !closed && strings.Contains(left, "parameter") && len(arguments) == 0 {
		return Call{}, "", false
	}
	return Call{name, marshal(arguments)}, rest, true
}

// trimClose removes the close of a block.
func trimClose(s string) string {
	if t := strings.TrimLeft(s, " \t\r\n"); strings.HasPrefix(t, "</tool_call>") {
		return t[len("</tool_call>"):]
	}
	return s
}

// valueOf returns a JSON value, or the text itself when it is not JSON.
func valueOf(s string) any {
	decoder := json.NewDecoder(strings.NewReader(strings.TrimSpace(s)))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return s
	}
	if _, err := decoder.Token(); err != io.EOF {
		return s
	}
	return value
}

// objectOf returns arguments as a JSON object. They can be an object, a string
// that contains one, or absent.
func objectOf(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", true
	}
	if raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return "", false
		}
		text, _ = escapeControls(strings.TrimSpace(text))
		raw = json.RawMessage(text)
	}
	value, ok := valueOf(string(raw)).(map[string]any)
	if !ok {
		return "", false
	}
	return marshal(value), true
}

// marshal writes arguments without HTML escapes, which would show in commands.
func marshal(value map[string]any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value) // strings, numbers, and containers of them always encode
	return strings.TrimSpace(out.String())
}

// escapeControls writes raw line breaks and tabs inside JSON strings, which models
// leave in file contents, as the escapes they stand for. added lists the output
// positions of the new backslashes.
func escapeControls(s string) (out string, added []int) {
	if !strings.ContainsAny(s, "\n\r\t") {
		return s, nil
	}
	var b strings.Builder
	inside, escaped := false, false
	for i := range len(s) {
		c := s[i]
		if kind := strings.IndexByte("\n\r\t", c); kind >= 0 && inside && !escaped {
			added = append(added, b.Len())
			_ = b.WriteByte('\\')
			_ = b.WriteByte("nrt"[kind])
			continue
		}
		switch {
		case escaped:
			escaped = false
		case c == '\\':
			escaped = inside
		case c == '"':
			inside = !inside
		}
		_ = b.WriteByte(c)
	}
	return b.String(), added
}
