package openai

import (
	"regexp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// request_filtered.go recognizes strict channel-filtered OpenAI error envelopes and
// stateless text request bodies safe to replay to another gateway host.

// requestFilteredMessage is the exact fixed relay template; arbitrary moderation prose
// decorated with the same suffix is not a routing signal.
var requestFilteredMessage = regexp.MustCompile(`^(请求被策略拒绝|Request filtered) \(code: request_filtered\)( \(request id: [0-9A-Za-z_-]{1,128}\))?$`)

// IsOpenAIRequestFiltered reports whether body is a complete JSON error object whose
// fields and message match the narrow request_filtered grammar. Duplicate keys,
// unknown fields, conflicting codes, and extra trailing bytes are rejected.
func IsOpenAIRequestFiltered(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	errObject := root.Get("error")
	if !filteredObjectKeys(errObject, "code", "type", "message", "param") || !filteredObjectKeys(root, "error") {
		return false
	}
	typ, code, msg := errObject.Get("type"), errObject.Get("code"), errObject.Get("message")
	switch typ.String() {
	case "new_api_error", "invalid_request_error", "":
	default:
		return false
	}
	if (typ.Exists() && typ.Type != gjson.String) || (msg.Exists() && msg.Type != gjson.String) {
		return false
	}
	param := errObject.Get("param")
	wrapped := typ.Str == "new_api_error" && requestFilteredMessage.MatchString(msg.Str)
	if param.Type != gjson.Null && (!wrapped || param.Type != gjson.String || param.Str != "") {
		return false
	}
	if code.Str == "request_rejected" {
		return wrapped
	}
	if code.Exists() && code.Str != "request_filtered" {
		return false
	}
	if requestFilteredMessage.MatchString(msg.Str) {
		return code.Exists() || typ.Str == "new_api_error"
	}
	return code.Exists() && (msg.Str == "" || msg.Str == "Request filtered" || msg.Str == "request_filtered" || msg.Str == "请求被策略拒绝")
}

// IsOpenAIRequestFilteredReplaySafe examines original or per-attempt request bytes
// before replay. Only stateless text with store omitted or false and no tools,
// files, encrypted reasoning, item references, or continuation identifiers qualifies.
func IsOpenAIRequestFilteredReplaySafe(body []byte, imageIntent bool) bool {
	if imageIntent || !gjson.ValidBytes(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	model := strings.ToLower(strings.TrimSpace(root.Get("model").String()))
	if strings.HasPrefix(model, "gpt-image-") || model == "grok-imagine" || model == "grok-imagine-edit" || strings.HasPrefix(model, "grok-imagine-image") {
		return false
	}
	if !filteredObjectKeys(root, "model", "input", "instructions", "stream", "store", "temperature", "top_p", "max_output_tokens", "reasoning", "text", "service_tier", "prompt_cache_key") {
		return false
	}
	for _, field := range []string{"model", "instructions", "service_tier", "prompt_cache_key", "reasoning.effort", "reasoning.summary", "text.verbosity"} {
		if value := root.Get(field); value.Exists() && value.Type != gjson.String {
			return false
		}
	}
	for _, field := range []string{"temperature", "top_p", "max_output_tokens"} {
		if value := root.Get(field); value.Exists() && value.Type != gjson.Number {
			return false
		}
	}
	if stream := root.Get("stream"); stream.Exists() && stream.Type != gjson.True && stream.Type != gjson.False {
		return false
	}
	if store := root.Get("store"); store.Exists() && store.Type != gjson.False {
		return false
	}
	if reasoning := root.Get("reasoning"); reasoning.Exists() && !filteredObjectKeys(reasoning, "effort", "summary") {
		return false
	}
	if text := root.Get("text"); text.Exists() && !filteredObjectKeys(text, "verbosity") {
		return false
	}
	input := root.Get("input")
	if input.Type == gjson.String {
		return true
	}
	return filteredObjectArray(input, func(item gjson.Result) bool {
		if !filteredObjectKeys(item, "type", "role", "content") || (item.Get("type").Exists() && item.Get("type").Str != "message") {
			return false
		}
		switch item.Get("role").Str {
		case "system", "developer", "user", "assistant":
		default:
			return false
		}
		content := item.Get("content")
		if content.Type == gjson.String {
			return true
		}
		return filteredObjectArray(content, func(part gjson.Result) bool {
			return filteredObjectKeys(part, "type", "text") && part.Get("type").Str == "input_text" && part.Get("text").Type == gjson.String
		})
	})
}

// filteredObjectKeys rejects non-objects, duplicate keys, and unlisted keys. Error
// matching treats unknown fields as potential private state rather than ignoring them.
func filteredObjectKeys(value gjson.Result, fields ...string) bool {
	if !value.IsObject() {
		return false
	}
	seen := make(map[string]bool, len(fields))
	valid := true
	value.ForEach(func(key, _ gjson.Result) bool {
		valid = !seen[key.Str] && slices.Contains(fields, key.Str)
		seen[key.Str] = true
		return valid
	})
	return valid
}

// filteredObjectArray requires a nonempty array whose every element passes check.
func filteredObjectArray(value gjson.Result, check func(gjson.Result) bool) bool {
	if !value.IsArray() {
		return false
	}
	valid := false
	value.ForEach(func(_, item gjson.Result) bool {
		valid = check(item)
		return valid
	})
	return valid
}
