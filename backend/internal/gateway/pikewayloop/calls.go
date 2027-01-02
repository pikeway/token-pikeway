package pikewayloop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// calls.go recognizes a conversation that goes round one tool call: the model
// asks for it, the agent returns the same result, and the model asks again. The
// whole loop is in the request, so nothing is remembered between requests.
//
// A turn is the assistant's calls together with their results. Turns are equal
// when the names, arguments, and results are. Anything the user says, a changed
// result, and any content that is not understood here start the count again.

const (
	// Kinds of conversation items.
	assistantItem itemKind = iota + 1
	userItem
	noteItem // system or developer text between turns
	skipItem // content that does not separate turns

	// RemindTurns equal turns in a row get the model a reminder. One more turn
	// shows that it did not help, and the conversation is stopped.
	RemindTurns = 8
	// maxItems newest conversation items are read. Nine turns are 18 messages, or
	// 63 Responses items with reasoning and three calls in each turn.
	maxItems = 72

	reminder = "[This tool call has now been made %d times in a row with the same arguments and returned the same result each time. Making it again will not change the result: take a different approach, or stop and tell the user what is in the way.]"
)

var (
	// resultMarks appear in every tool result, so most requests need no parsing.
	resultMarks = map[protocol.ProtocolID]string{
		protocol.ProtocolAnthropicMessages:     `"tool_result"`,
		protocol.ProtocolOpenAIChatCompletions: `"tool_call_id"`,
		protocol.ProtocolOpenAIResponses:       `_output"`,
		protocol.ProtocolGeminiGenerateContent: `"function`,
	}
	conversationField = map[protocol.ProtocolID]string{
		protocol.ProtocolAnthropicMessages:     "messages",
		protocol.ProtocolOpenAIChatCompletions: "messages",
		protocol.ProtocolOpenAIResponses:       "input",
		protocol.ProtocolGeminiGenerateContent: "contents",
	}

	// runNoise is what agents write about a run rather than about its result.
	runNoise = regexp.MustCompile(`(?m)^(Wall time:? )[0-9.]+|^(Chunk ID: )\S+|("duration_seconds"\s*:\s*)[0-9.eE+-]+`)

	// Waiting for something returns the same result by design.
	waitName  = regexp.MustCompile(`(?i)(^|[^a-z])(sleep|wait|delay|pause|poll)([^a-z]|$)`)
	waitShell = regexp.MustCompile(`\bsleep\s+[0-9]`)
	camelCase = regexp.MustCompile(`([a-z])([A-Z])`)
	waitOnly  = regexp.MustCompile(`(?i)^(duration|delay|timeout|milliseconds|ms|seconds|secs?|minutes)(_(ms|s|seconds))?$`)
)

// itemKind is the role of an item in the alternation of turns.
type itemKind int

// call is one tool call.
type call struct{ id, name, arguments string }

// item is one normalized conversation item.
type item struct {
	kind    itemKind
	calls   []call
	results map[string]string // results by call ID
	other   string            // everything else the user's side said
}

// Loop is a conversation that repeats one turn.
type Loop struct {
	Turns int      // equal turns at the end
	Tools []string // names of the repeated calls
}

// FindLoop reports whether the conversation ends in at least RemindTurns equal turns.
func FindLoop(source protocol.ProtocolID, body []byte) (Loop, bool) {
	mark := resultMarks[source]
	if mark == "" || bytes.Count(body, []byte(mark)) < RemindTurns {
		return Loop{}, false
	}
	return findLoop(source, newest(gjson.GetBytes(body, conversationField[source])))
}

// newest returns the last items of a conversation.
func newest(list gjson.Result) []gjson.Result {
	if !list.IsArray() {
		return nil
	}
	items := list.Array()
	return items[max(0, len(items)-maxItems):]
}

// findLoop compares turns from the newest one back to the first that differs.
func findLoop(source protocol.ProtocolID, items []gjson.Result) (Loop, bool) {
	var (
		loop  Loop
		first uint64
		user  = item{kind: userItem, results: map[string]string{}}
		model item
	)
	// closeTurn compares the turn collected so far and reports whether to go on.
	closeTurn := func() bool {
		if len(model.calls) == 0 || len(user.results) == 0 {
			return false
		}
		sum := turnSum(model.calls, user)
		if loop.Turns == 0 {
			if !slices.ContainsFunc(model.calls, func(c call) bool { return !waits(c) }) {
				return false
			}
			first = sum
			for _, c := range model.calls {
				loop.Tools = append(loop.Tools, c.name)
			}
		} else if sum != first {
			return false
		}
		loop.Turns++
		user, model = item{kind: userItem, results: map[string]string{}}, item{}
		return true
	}
	for _, raw := range slices.Backward(items) {
		next := readItem(source, raw)
		switch next.kind {
		case assistantItem:
			model.kind = assistantItem
			model.calls = append(model.calls, next.calls...)
		case userItem, noteItem:
			if model.kind == assistantItem && !closeTurn() {
				return loop, loop.Turns >= RemindTurns
			}
			if next.kind == noteItem && len(next.other) == 0 {
				continue
			}
			for id, result := range next.results {
				user.results[id] = result
			}
			user.other = next.other + "\x00" + user.other
		case skipItem:
		default:
			return loop, loop.Turns >= RemindTurns
		}
	}
	if model.kind == assistantItem {
		closeTurn()
	}
	return loop, loop.Turns >= RemindTurns
}

// turnSum combines a turn's calls with their results. The order of calls and
// their IDs differ between equal turns and do not count.
func turnSum(calls []call, user item) uint64 {
	var parts []string
	matched := make(map[string]bool, len(calls))
	for _, c := range calls {
		matched[c.id] = true
		parts = append(parts, c.name+"\x00"+steadyJSON(c.arguments)+"\x00"+user.results[c.id])
	}
	for id, result := range user.results {
		if !matched[id] {
			parts = append(parts, "\x00"+result)
		}
	}
	slices.Sort(parts)
	return maphash.String(seed, strings.Join(parts, "\x01")+"\x02"+user.other)
}

// steadyJSON writes JSON with its keys in one order.
func steadyJSON(raw string) string {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil || decoder.More() {
		return raw
	}
	steady, err := json.Marshal(value)
	if err != nil {
		return raw
	}
	return string(steady)
}

// waits reports a call that only passes time.
func waits(c call) bool {
	name := c.name
	for _, separator := range []string{"__", ".", "/", ":"} {
		if i := strings.LastIndex(name, separator); i >= 0 {
			name = name[i+len(separator):] // a server called "wait" has other tools
		}
	}
	if waitName.MatchString(camelCase.ReplaceAllString(name, "${1}_${2}")) || waitShell.MatchString(c.arguments) {
		return true
	}
	only, fields := true, 0
	gjson.Parse(c.arguments).ForEach(func(key, value gjson.Result) bool {
		fields++
		only = value.Type == gjson.Number && waitOnly.MatchString(key.String())
		return only
	})
	return only && fields > 0
}

// readItem normalizes one conversation item. Unknown content returns no kind.
func readItem(source protocol.ProtocolID, raw gjson.Result) item {
	switch source {
	case protocol.ProtocolAnthropicMessages:
		return readMessage(raw)
	case protocol.ProtocolOpenAIChatCompletions:
		return readChat(raw)
	case protocol.ProtocolOpenAIResponses:
		return readResponses(raw)
	case protocol.ProtocolGeminiGenerateContent:
		return readGemini(raw)
	}
	return item{}
}

// readMessage reads a Messages turn. Cache markers move with every request and
// therefore are not part of a turn.
func readMessage(raw gjson.Result) item {
	content := raw.Get("content")
	switch raw.Get("role").String() {
	case "assistant":
		out := item{kind: assistantItem}
		content.ForEach(func(_, block gjson.Result) bool {
			if block.Get("type").String() == "tool_use" {
				out.calls = append(out.calls, call{block.Get("id").String(), block.Get("name").String(), block.Get("input").Raw})
			}
			return true
		})
		return out
	case "user":
		out := item{kind: userItem, results: map[string]string{}}
		if content.Type == gjson.String {
			out.other = content.Str
			return out
		}
		content.ForEach(func(_, block gjson.Result) bool {
			if block.Get("type").String() == "tool_result" {
				out.results[block.Get("tool_use_id").String()] = block.Get("is_error").Raw + resultText(block.Get("content"))
			} else {
				out.other += "\x00" + partText(block)
			}
			return true
		})
		return out
	case "system", "developer":
		return item{kind: noteItem, other: resultText(content)}
	}
	return item{}
}

// readChat reads a Chat Completions message.
func readChat(raw gjson.Result) item {
	content := raw.Get("content")
	switch raw.Get("role").String() {
	case "assistant":
		out := item{kind: assistantItem}
		raw.Get("tool_calls").ForEach(func(_, c gjson.Result) bool {
			out.calls = append(out.calls, call{c.Get("id").String(), c.Get("function.name").String(), c.Get("function.arguments").String()})
			return true
		})
		return out
	case "tool":
		return item{kind: userItem, results: map[string]string{raw.Get("tool_call_id").String(): resultText(content)}}
	case "user":
		return item{kind: userItem, other: "user" + resultText(content)}
	case "system", "developer":
		return item{kind: noteItem, other: resultText(content)}
	}
	return item{}
}

// readResponses reads one Responses input item.
func readResponses(raw gjson.Result) item {
	id := raw.Get("call_id").String()
	switch raw.Get("type").String() {
	case "function_call":
		return item{kind: assistantItem, calls: []call{{id, raw.Get("name").String(), raw.Get("arguments").String()}}}
	case "custom_tool_call":
		return item{kind: assistantItem, calls: []call{{id, raw.Get("name").String(), raw.Get("input").String()}}}
	case "function_call_output", "custom_tool_call_output":
		return item{kind: userItem, results: map[string]string{id: resultText(raw.Get("output"))}}
	case "reasoning":
		return item{kind: skipItem}
	case "message", "":
		switch raw.Get("role").String() {
		case "assistant":
			return item{kind: assistantItem}
		case "user":
			return item{kind: userItem, other: "user" + resultText(raw.Get("content"))}
		case "system", "developer":
			return item{kind: noteItem, other: resultText(raw.Get("content"))}
		}
	}
	return item{}
}

// readGemini reads one Gemini content. Calls without an ID are paired in order.
func readGemini(raw gjson.Result) item {
	out := item{kind: userItem, results: map[string]string{}}
	if raw.Get("role").String() == "model" {
		out.kind = assistantItem
	}
	number := 0
	raw.Get("parts").ForEach(func(_, part gjson.Result) bool {
		c, result := part.Get("functionCall"), part.Get("functionResponse")
		id := func(value gjson.Result) string {
			if id := value.Get("id").String(); id != "" {
				return id
			}
			number++
			return fmt.Sprint("#", number)
		}
		switch {
		case c.Exists():
			out.calls = append(out.calls, call{id(c), c.Get("name").String(), c.Get("args").Raw})
		case result.Exists():
			out.results[id(result)] = steadyResult(steadyJSON(result.Get("response").Raw))
		case out.kind == userItem:
			out.other += "\x00" + part.Raw
		}
		return true
	})
	return out
}

// resultText reads a result that is a string or a list of parts.
func resultText(content gjson.Result) string {
	if !content.IsArray() {
		return steadyResult(content.String())
	}
	var out strings.Builder
	content.ForEach(func(_, part gjson.Result) bool {
		out.WriteString(partText(part))
		out.WriteByte(0)
		return true
	})
	return out.String()
}

// partText reads one content part. Anything but text is compared as written.
func partText(part gjson.Result) string {
	if text := part.Get("text"); text.Type == gjson.String {
		return steadyResult(text.Str)
	}
	if cleaned, err := sjson.Delete(part.Raw, "cache_control"); err == nil {
		return cleaned
	}
	return part.Raw
}

// steadyResult removes what differs each time the same command runs.
func steadyResult(s string) string { return runNoise.ReplaceAllString(s, "${1}${2}${3}#") }

// Remind adds a line for the model to the newest tool result. It reports false
// when that result has no place for text, such as a screenshot.
func Remind(source protocol.ProtocolID, body []byte, turns int) ([]byte, bool) {
	field := conversationField[source]
	items := gjson.GetBytes(body, field).Array()
	note := fmt.Sprintf(reminder, turns)
	for i, raw := range slices.Backward(items) {
		path := fmt.Sprintf("%s.%d.", field, i)
		switch source {
		case protocol.ProtocolAnthropicMessages:
			if raw.Get("role").String() != "user" {
				continue
			}
			for j, block := range slices.Backward(raw.Get("content").Array()) {
				if block.Get("type").String() == "tool_result" {
					return withNote(body, fmt.Sprintf("%scontent.%d.content", path, j), block.Get("content"), note, "text")
				}
			}
			return body, false
		case protocol.ProtocolOpenAIChatCompletions:
			if raw.Get("role").String() == "tool" {
				return withNote(body, path+"content", raw.Get("content"), note, "text")
			}
		case protocol.ProtocolOpenAIResponses:
			if kind := raw.Get("type").String(); kind == "function_call_output" || kind == "custom_tool_call_output" {
				return withNote(body, path+"output", raw.Get("output"), note, "input_text")
			}
		case protocol.ProtocolGeminiGenerateContent:
			for j, part := range slices.Backward(raw.Get("parts").Array()) {
				if response := part.Get("functionResponse.response"); response.IsObject() {
					path = fmt.Sprintf("%sparts.%d.functionResponse.response.", path, j)
					if output := response.Get("output"); output.Type == gjson.String {
						return withNote(body, path+"output", output, note, "")
					}
					return withNote(body, path+"note", response.Get("note"), note, "")
				}
			}
			return body, false
		}
	}
	return body, false
}

// withNote appends a note to text or to a list of parts.
func withNote(body []byte, path string, old gjson.Result, note, part string) ([]byte, bool) {
	var changed []byte
	var err error
	switch {
	case old.Type == gjson.Null:
		changed, err = sjson.SetBytes(body, path, note)
	case old.Type == gjson.String:
		changed, err = sjson.SetBytes(body, path, strings.TrimLeft(old.Str+"\n\n"+note, "\n"))
	case old.IsArray() && part != "":
		changed, err = sjson.SetBytes(body, path+".-1", map[string]string{"type": part, "text": note})
	default:
		return body, false
	}
	return changed, err == nil
}

// Notice explains a stopped conversation to the user, in Chinese when the user
// wrote Chinese. It becomes part of the conversation, so it names no product.
func (l Loop) Notice(source protocol.ProtocolID, body []byte) string {
	tools := strings.Join(slices.Compact(slices.Clone(l.Tools)), ", ")
	if writesChinese(source, body) {
		return fmt.Sprintf("这一轮在发给模型之前已停止：同一个工具调用（%s）连续执行了 %d 次，每次结果都一样，继续下去只会消耗额度。请告诉我接下来怎么做，对话可以继续。", tools, l.Turns)
	}
	return fmt.Sprintf("This turn was stopped before it reached the model: the same tool call (%s) ran %d times in a row and returned the same result every time, so going on would only use up quota. Tell me how to proceed and the conversation continues.", tools, l.Turns)
}

// writesChinese looks at the newest text that the user wrote. Blocks in angle
// brackets come from the agent.
func writesChinese(source protocol.ProtocolID, body []byte) bool {
	for _, raw := range slices.Backward(gjson.GetBytes(body, conversationField[source]).Array()) {
		if raw.Get("role").String() != "user" {
			continue
		}
		content := raw.Get("content")
		if source == protocol.ProtocolGeminiGenerateContent {
			content = raw.Get("parts")
		}
		texts := []string{content.Str}
		for _, part := range content.Array() {
			texts = append(texts, part.Get("text").String())
		}
		for _, text := range texts {
			if text = strings.TrimSpace(text); text != "" && text[0] != '<' {
				return strings.ContainsFunc(text, func(c rune) bool { return unicode.Is(unicode.Han, c) })
			}
		}
	}
	return false
}
