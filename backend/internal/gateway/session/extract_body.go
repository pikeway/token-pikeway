package session

import (
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
	protocolopenai "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// extract_body.go reads session signals and the opening prompt from a request
// body. It indexes the top-level fields once, because looking up dozens of
// mostly absent fields would rescan a body of several megabytes each time.
//
// Values are borrowed views of the body. Identifiers are cloned before they
// leave this file, so the caller can reuse the body afterwards.

// Labels that keep digests apart from each other and from declared identifiers.
const (
	contentDigestPrefix = "content:"
	systemDigestPrefix  = "system:"
)

// bodyView is one JSON object of the request, indexed by its own keys.
type bodyView struct {
	prefix string // path of the object within the body
	raw    string
	fields map[string]gjson.Result
}

// requestBody is the body object, followed by the request it wraps if any.
type requestBody []bodyView

// parseBody indexes body. Anything but a JSON object has no signals. Malformed
// JSON yields the fields before the damage, as other affinity code does; the
// request path validates the document.
func parseBody(body []byte) requestBody {
	root := wirejson.ParseView(body)
	if !root.IsObject() {
		return nil
	}
	top := newBodyView("", root)
	views := requestBody{top}
	// Code Assist and Antigravity wrap a Gemini request in "request".
	if wrapped := top.fields["request"]; wrapped.IsObject() && !top.fields["contents"].Exists() {
		views = append(views, newBodyView("request.", wrapped))
	}
	// A Responses WebSocket frame can wrap the request in "response".
	if wrapped := top.fields["response"]; wrapped.IsObject() && top.fields["type"].String() == "response.create" {
		views = append(views, newBodyView("response.", wrapped))
	}
	return views
}

func newBodyView(prefix string, object gjson.Result) bodyView {
	view := bodyView{prefix: prefix, raw: object.Raw, fields: make(map[string]gjson.Result)}
	object.ForEach(func(key, value gjson.Result) bool {
		// The first duplicate wins, as in gjson lookups elsewhere.
		if _, exists := view.fields[key.Str]; !exists {
			view.fields[key.Str] = value
		}
		return true
	})
	return view
}

func (v bodyView) get(path string) gjson.Result {
	key, rest, nested := strings.Cut(path, ".")
	value := v.fields[key]
	if !nested {
		return value
	}
	if !value.IsObject() {
		return gjson.Result{}
	}
	return value.Get(rest)
}

// text returns the first nonblank string among paths and where it was found.
func (b requestBody) text(paths ...string) (value, source string) {
	for _, path := range paths {
		for _, view := range b {
			if result := view.get(path); result.Type == gjson.String && strings.TrimSpace(result.Str) != "" {
				return result.Str, view.prefix + path
			}
		}
	}
	return "", ""
}

// id returns the first valid identifier among paths and where it was found.
// Strings and numbers can be identifiers; an invalid value lets later paths win.
func (b requestBody) id(paths ...string) (value, source string) {
	for _, path := range paths {
		for _, view := range b {
			result := view.get(path)
			if result.Type != gjson.String && result.Type != gjson.Number {
				continue
			}
			if id := sessionID(result.String()); id != "" {
				return id, view.prefix + path
			}
		}
	}
	return "", ""
}

// flag reports whether any path holds true.
func (b requestBody) flag(paths ...string) bool {
	for _, path := range paths {
		for _, view := range b {
			if view.get(path).Type == gjson.True {
				return true
			}
		}
	}
	return false
}

// compacts reports a request that asks for a summary of the conversation, either
// with a Codex trigger item or with the Claude Code compact prompt.
func (b requestBody) compacts(body []byte) bool {
	for _, view := range b {
		if strings.Contains(view.raw, "compaction_trigger") && protocolopenai.HasCompactionTriggerInInput([]byte(view.raw)) {
			return true
		}
	}
	return anthropic.IsClaudeCodeCompaction(body)
}

// inferredID derives an identifier from the opening of the conversation and
// names the evidence. The first user message is the only user input present in
// every later turn, so it is what tells conversations apart. A system prompt
// alone is weaker evidence, which ForPurpose does not accept for routing.
func (b requestBody) inferredID() (id, evidence string) {
	system, user := b.opening()
	switch {
	case strings.TrimSpace(user) != "":
		// The length keeps text from moving between the two parts unnoticed.
		return contentDigestPrefix + HashContent(strconv.Itoa(len(system))+":"+system+user), InferredFromContent
	case strings.TrimSpace(system) != "":
		return systemDigestPrefix + HashContent(system), InferredFromSystemPrompt
	default:
		return "", ""
	}
}

// opening returns the text of the leading system prompt and of the first user
// message in any supported protocol. Text ignores cache_control markers, which
// clients move from turn to turn.
func (b requestBody) opening() (system, user string) {
	for _, view := range b {
		var systemText, userText strings.Builder
		for _, field := range []string{"system", "instructions", "systemInstruction", "system_instruction"} {
			appendOpeningText(&systemText, view.fields[field])
		}
		for _, field := range []string{"messages", "contents", "input"} {
			if history := view.fields[field]; history.Exists() {
				appendOpening(&systemText, &userText, history)
				break
			}
		}
		if systemText.Len() > 0 || userText.Len() > 0 {
			return systemText.String(), userText.String()
		}
	}
	return "", ""
}

// appendOpening reads history up to its first user message, which ends the
// opening even when it holds no text.
func appendOpening(system, user *strings.Builder, history gjson.Result) {
	if !history.IsArray() {
		appendOpeningText(user, history)
		return
	}
	leading := true // instructions after the first turn are not part of the opening
	history.ForEach(func(_, item gjson.Result) bool {
		if item.Type == gjson.String {
			appendOpeningText(user, item)
			return false
		}
		content := item.Get("content")
		if !content.Exists() {
			content = item.Get("parts")
		}
		role := item.Get("role").String()
		switch {
		case role == "system" || role == "developer":
			if leading {
				appendOpeningText(system, content)
			}
			return true
		case role == "user" || role == "" && content.Exists() && item.Get("type").String() == "":
			appendOpeningText(user, content)
			return false
		case item.Get("type").String() == "input_text":
			appendOpeningText(user, item.Get("text"))
			return false
		default:
			leading = false
			return true
		}
	})
}

// appendOpeningText appends a string, the text of content parts, or the parts of
// a Gemini content object.
func appendOpeningText(builder *strings.Builder, content gjson.Result) {
	switch {
	case content.Type == gjson.String:
		_, _ = builder.WriteString(content.Str)
	case content.IsArray():
		content.ForEach(func(_, part gjson.Result) bool {
			if part.Type == gjson.String {
				_, _ = builder.WriteString(part.Str)
				return true
			}
			switch part.Get("type").String() {
			case "", "text", "input_text":
				_, _ = builder.WriteString(part.Get("text").String())
			}
			return true
		})
	case content.IsObject():
		appendOpeningText(builder, content.Get("parts"))
	}
}
