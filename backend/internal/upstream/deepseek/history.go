package deepseek

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// history.go adjusts conversation history to two rules of DeepSeek's own API.
// Both functions return body itself when nothing has to change.

// thinkingPlaceholder stands for reasoning the client did not send back.
// DeepSeek treats an empty string as missing and does not check signatures.
const thinkingPlaceholder = `{"type":"thinking","thinking":" "}`

// movedMediaNote replaces images in a tool output, in the words that protocol
// conversion uses for the same move.
const movedMediaNote = "[Tool output media moved to the following user message]"

// IsOfficialURL reports whether raw points at DeepSeek's own API.
func IsOfficialURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(u.Hostname(), "api.deepseek.com")
}

// FillMissingThinking puts a placeholder thinking block in front of assistant
// messages that call tools without one. In thinking mode, which is DeepSeek's
// default, the Messages endpoint rejects such history with 400.
func FillMissingThinking(body []byte) []byte {
	switch strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "thinking.type").String())) {
	case "disabled":
		return body
	case "enabled", "adaptive":
	default:
		if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(body, "output_config.effort").String()), "none") {
			return body
		}
	}
	out := body
	for i, msg := range gjson.GetBytes(body, "messages").Array() {
		content := msg.Get("content")
		if msg.Get("role").String() != "assistant" || !content.IsArray() {
			continue
		}
		callsTool, hasThinking := false, false
		for _, block := range content.Array() {
			switch block.Get("type").String() {
			case "tool_use":
				callsTool = true
			case "thinking", "redacted_thinking":
				hasThinking = true
			}
		}
		if !callsTool || hasThinking {
			continue
		}
		next, err := sjson.SetRawBytes(out, "messages."+strconv.Itoa(i)+".content", []byte("["+thinkingPlaceholder+","+content.Raw[1:]))
		if err != nil {
			return body
		}
		out = next
	}
	return out
}

// LiftToolOutputImages moves images out of Responses tool outputs into one user
// message behind them, because DeepSeek accepts only text there. It also wants
// the outputs of parallel calls next to each other, so system and developer
// notices between them move behind the images.
func LiftToolOutputImages(body []byte) []byte {
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() || !strings.Contains(input.Raw, "input_image") {
		return body
	}
	items := input.Array()
	out := make([]string, 0, len(items)+1)
	changed := false
	for i := 0; i < len(items); {
		if !isToolOutput(items[i]) {
			out = append(out, items[i].Raw)
			i++
			continue
		}
		start := i
		var outputs, images, notices []string
		for ; i < len(items); i++ {
			if isToolOutput(items[i]) {
				raw, lifted := liftOutputImages(items[i])
				outputs = append(outputs, raw)
				images = append(images, lifted...)
			} else if isInstruction(items[i]) {
				notices = append(notices, items[i].Raw)
			} else {
				break
			}
		}
		if len(images) == 0 {
			for _, item := range items[start:i] {
				out = append(out, item.Raw)
			}
			continue
		}
		changed = true
		out = append(out, outputs...)
		out = append(out, `{"type":"message","role":"user","content":[`+strings.Join(images, ",")+`]}`)
		out = append(out, notices...)
	}
	if !changed {
		return body
	}
	next, err := sjson.SetRawBytes(body, "input", []byte("["+strings.Join(out, ",")+"]"))
	if err != nil {
		return body
	}
	return next
}

// isToolOutput reports whether item answers a function or custom tool call.
func isToolOutput(item gjson.Result) bool {
	kind := item.Get("type").String()
	return kind == "function_call_output" || kind == "custom_tool_call_output"
}

// isInstruction reports whether item is a system or developer message.
func isInstruction(item gjson.Result) bool {
	kind, role := item.Get("type").String(), item.Get("role").String()
	return (kind == "" || kind == "message") && (role == "system" || role == "developer")
}

// liftOutputImages returns item without the images of its output, and those
// images as message parts after a text that names the call. An item without
// images comes back unchanged.
func liftOutputImages(item gjson.Result) (string, []string) {
	output := item.Get("output")
	if !output.IsArray() {
		return item.Raw, nil
	}
	var images, texts, rest []string
	onlyText := true
	for _, part := range output.Array() {
		if part.Get("type").String() == "input_image" {
			images = append(images, part.Raw)
			continue
		}
		rest = append(rest, part.Raw)
		if part.Get("type").String() != "input_text" {
			onlyText = false
		} else if text := part.Get("text").String(); text != "" {
			texts = append(texts, text)
		}
	}
	if len(images) == 0 {
		return item.Raw, nil
	}
	var next string
	var err error
	if onlyText {
		next, err = sjson.Set(item.Raw, "output", strings.Join(append(texts, movedMediaNote), "\n"))
	} else {
		next, err = sjson.SetRaw(item.Raw, "output", "["+strings.Join(append(rest, textPart(movedMediaNote)), ",")+"]")
	}
	if err != nil {
		return item.Raw, nil
	}
	return next, append([]string{textPart("[Tool output media for call " + item.Get("call_id").String() + "]")}, images...)
}

// textPart returns one input_text part holding text.
func textPart(text string) string {
	part, _ := sjson.Set(`{"type":"input_text"}`, "text", text)
	return part
}
