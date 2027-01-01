package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

// completions.go translates legacy Completions requests and results to and from
// Chat Completions.
// A prompt becomes one user message and parameters with the same meaning keep
// their raw JSON value. Everything Chat cannot reproduce is refused, because a
// merged prompt or a dropped option would return a different result without any
// sign of it.

// completionsChatFields lists the parameters that have the same name and meaning
// in both protocols.
var completionsChatFields = map[string]bool{
	"model": true, "max_tokens": true, "temperature": true, "top_p": true, "n": true,
	"stream": true, "stream_options": true, "stop": true, "seed": true, "user": true,
	"presence_penalty": true, "frequency_penalty": true, "logit_bias": true,
}

// ConvertCompletionsRequest converts a legacy Completions body to a Chat body.
// The caller has checked that body is one JSON object without repeated keys. The
// returned error is safe to show to the client.
func ConvertCompletionsRequest(body []byte) ([]byte, error) {
	fields := []byte{'{'}
	var prompt gjson.Result
	var rejected error
	gjson.ParseBytes(body).ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		switch {
		case name == "prompt":
			prompt = value
		case value.Type == gjson.Null:
			// A null parameter selects its default in both protocols.
		case completionsChatFields[name]:
			fields = append(fields, key.Raw...)
			fields = append(fields, ':')
			fields = append(fields, value.Raw...)
			fields = append(fields, ',')
		case !completionsDefault(name, value):
			rejected = fmt.Errorf("unsupported parameter for /v1/completions: %s", name)
		}
		return rejected == nil
	})
	if rejected != nil {
		return nil, rejected
	}
	switch {
	case prompt.IsArray():
		return nil, errors.New("prompt must be a single string; prompt arrays and token arrays are not supported")
	case prompt.Type == gjson.Null:
		return nil, errors.New("prompt is required")
	case prompt.Type != gjson.String:
		return nil, errors.New("prompt must be a string")
	case prompt.String() == "":
		return nil, errors.New("prompt must not be empty")
	}
	fields = append(fields, `"messages":[{"role":"user","content":`...)
	fields = append(fields, prompt.Raw...)
	return append(fields, "}]}"...), nil
}

// completionsDefault reports whether a parameter without a Chat equivalent only
// states the default behavior, which some clients always send.
func completionsDefault(name string, value gjson.Result) bool {
	switch name {
	case "echo":
		return value.Type == gjson.False
	case "best_of":
		return value.Type == gjson.Number && value.Num == 1
	case "suffix":
		return value.Type == gjson.String && value.Str == ""
	default:
		return false
	}
}

// ConvertChatToCompletions converts one Chat result or stream chunk to the
// legacy shape. It keeps every other top-level field, such as id, model and
// usage, in place. Payloads without a choices array, including errors and the
// done sentinel, report false and stay as they are.
func ConvertChatToCompletions(payload []byte) ([]byte, bool) {
	if !gjson.ValidBytes(payload) {
		return nil, false
	}
	root := gjson.ParseBytes(payload)
	if !root.IsObject() || !root.Get("choices").IsArray() {
		return nil, false
	}
	out := []byte(`{"object":"text_completion"`)
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.String() {
		case "object":
			return true
		case "choices":
			out = append(out, `,"choices":[`...)
			for i, choice := range value.Array() {
				if i > 0 {
					out = append(out, ',')
				}
				out = appendCompletionChoice(out, choice)
			}
			out = append(out, ']')
			return true
		}
		out = append(out, ',')
		out = append(out, key.Raw...)
		out = append(out, ':')
		out = append(out, value.Raw...)
		return true
	})
	return append(out, '}'), true
}

// appendCompletionChoice writes one legacy choice. Role-only and reasoning-only
// chunks have no answer text yet and produce an empty string.
func appendCompletionChoice(out []byte, choice gjson.Result) []byte {
	message := choice.Get("delta")
	if !message.Exists() {
		message = choice.Get("message")
	}
	index, finish := choice.Get("index").Raw, choice.Get("finish_reason").Raw
	if index == "" {
		index = "0"
	}
	if finish == "" {
		finish = "null"
	}
	out = append(out, `{"index":`...)
	out = append(out, index...)
	out = append(out, `,"text":`...)
	out = append(out, completionText(message)...)
	out = append(out, `,"logprobs":null,"finish_reason":`...)
	out = append(out, finish...)
	return append(out, '}')
}

// completionText returns the visible answer as a JSON string. A refusal is the
// answer when there is no content.
func completionText(message gjson.Result) string {
	content := message.Get("content")
	if content.Type == gjson.String && content.Str != "" {
		return content.Raw
	}
	if content.IsArray() {
		var text strings.Builder
		for _, part := range content.Get("#.text").Array() {
			_, _ = text.WriteString(part.String())
		}
		encoded := new(bytes.Buffer)
		encoder := json.NewEncoder(encoded)
		encoder.SetEscapeHTML(false)
		_ = encoder.Encode(text.String()) // a string always encodes
		return strings.TrimSpace(encoded.String())
	}
	if refusal := message.Get("refusal"); refusal.Type == gjson.String {
		return refusal.Raw
	}
	return `""`
}
