package openai

import (
	"encoding/json"
	"strings"
)

// pikeway_error_evidence.go isolates error evidence from echoed response content
// for overload rules and recognizes explicit quota exhaustion without a reset.

// CapacityRuleBody retains only error fields used by cooldown rules. Nested
// response errors precede top-level errors; flat compatible errors use the same
// field allowlist. Plain-text errors remain usable, while unrelated JSON fields
// never participate in keyword matching or persisted reasons.
func CapacityRuleBody(payload []byte) []byte {
	if !json.Valid(payload) {
		return payload
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(payload, &root) != nil {
		return nil
	}
	fields := root
	var response map[string]json.RawMessage
	_ = json.Unmarshal(root["response"], &response)
	for _, raw := range []json.RawMessage{response["error"], root["error"]} {
		if pikewayErrorObject(raw, &fields) {
			break
		}
	}
	errorFields := make(map[string]json.RawMessage)
	for _, key := range []string{"code", "type", "message", "param"} {
		var text string
		if value := fields[key]; json.Unmarshal(value, &text) == nil {
			errorFields[key] = value
		}
	}
	body, err := json.Marshal(map[string]any{"error": errorFields})
	if err != nil {
		return nil
	}
	return body
}

func pikewayErrorObject(raw json.RawMessage, fields *map[string]json.RawMessage) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return false
	}
	*fields = object
	return true
}

// IsUsageLimitReachedError accepts only structured code/type evidence. Messages,
// output and metadata cannot turn a burst limit into quota exhaustion.
func IsUsageLimitReachedError(payload []byte) bool {
	if IsSharedSubscriptionLimitError(payload) {
		return true
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(payload, &root) != nil {
		return false
	}
	var response map[string]json.RawMessage
	_ = json.Unmarshal(root["response"], &response)
	for _, raw := range []json.RawMessage{response["error"], root["error"]} {
		var fields map[string]json.RawMessage
		if !pikewayErrorObject(raw, &fields) {
			continue
		}
		for _, key := range []string{"code", "type"} {
			var text string
			if json.Unmarshal(fields[key], &text) == nil && strings.EqualFold(strings.TrimSpace(text), "usage_limit_reached") {
				return true
			}
		}
	}
	return false
}
