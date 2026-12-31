package openai

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// usage_limit_error.go extracts quota reset times and plan metadata from
// recognized usage-limit error responses.
// Usage-limit responses can report an absolute Unix reset timestamp, a relative
// seconds offset, or an OpenCode Go readable duration. Recognized error types
// gate those interpretations, and absolute reset evidence takes precedence
// before relative parsing consults the supplied clock.
//
// Readable duration parsing applies only to GoUsageLimitError. Structured
// numeric fields are converted as supplied, so callers decide whether a returned
// reset is future and applicable to their quota window. Plan metadata is read
// only from the supported OpenAI structured limit types.

// ParseUsageLimitResetTime returns a Unix-seconds reset for recognized
// structured limit errors. It accepts numeric or integer-string absolute resets
// before relative seconds and returns nil when no supported evidence can be
// read. The required now callback is used only by relative paths.
//
// GoUsageLimitError can fall back to positive readable duration components in
// its message. Other types do not use that text fallback. Structured numbers
// are decoded as float64 and converted to integers without range or future-time
// validation, while readable components reject duration overflow. This
// precedence keeps an explicit timestamp authoritative and gives callers the
// observed reset value to assess for their window.
func ParseUsageLimitResetTime(body []byte, now func() time.Time) *int64 {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	errObj, ok := parsed["error"].(map[string]any)
	if !ok {
		return nil
	}

	errType, _ := errObj["type"].(string)
	if errType != "usage_limit_reached" && errType != "rate_limit_exceeded" && errType != "GoUsageLimitError" {
		return nil
	}

	// An explicit Unix reset takes precedence over relative offsets, keeping
	// provider-supplied timestamps authoritative when both representations appear in one error.
	if resetsAt, ok := errObj["resets_at"].(float64); ok {
		ts := int64(resetsAt)
		return &ts
	}
	if resetsAt, ok := errObj["resets_at"].(string); ok {
		if ts, err := strconv.ParseInt(resetsAt, 10, 64); err == nil {
			return &ts
		}
	}

	// A relative offset is considered after absolute parsing fails; apply it
	// to the caller clock so the same response can be interpreted at observation time.
	if resetsInSeconds, ok := errObj["resets_in_seconds"].(float64); ok {
		ts := now().Unix() + int64(resetsInSeconds)
		return &ts
	}
	if resetsInSeconds, ok := errObj["resets_in_seconds"].(string); ok {
		if sec, err := strconv.ParseInt(resetsInSeconds, 10, 64); err == nil {
			ts := now().Unix() + sec
			return &ts
		}
	}

	// OpenCode Go can omit structured reset fields and retain readable duration
	// evidence. Limit this fallback to its typed error so unrelated messages cannot create a reset.
	if errType == "GoUsageLimitError" {
		message, _ := errObj["message"].(string)
		if resetAfter := upstream.StatedResetAfter(message, "resets in"); resetAfter > 0 {
			ts := now().Add(resetAfter).Unix()
			return &ts
		}
	}

	return nil
}

// ParseUsageLimitPlanType reads the normalized plan_type from supported OpenAI
// limit-error objects. Malformed JSON, missing objects, unsupported types, and
// nonstring plan values return empty text; GoUsageLimitError does not supply
// this plan metadata.
func ParseUsageLimitPlanType(body []byte) string {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}

	errObj, ok := parsed["error"].(map[string]any)
	if !ok {
		return ""
	}

	errType, _ := errObj["type"].(string)
	if errType != "usage_limit_reached" && errType != "rate_limit_exceeded" {
		return ""
	}

	planType, _ := errObj["plan_type"].(string)
	return strings.ToLower(strings.TrimSpace(planType))
}
