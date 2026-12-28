package upstream

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// error_message.go extracts diagnostic messages and codes from upstream error
// bodies and classifies selected failure signals.
// Error bodies can carry their message in a nested object, a top-level field,
// or another JSON object encoded inside the message string. Consumers need the
// same error text and code whether a compatible gateway adds that extra
// envelope. Path extraction here is best effort and can read fields from text
// that is not a complete JSON document.
//
// Message selection prefers the nested error, then detail, then the top-level
// message. Code selection prefers the outer code before looking inside the
// encoded message and trying a prefix ending at its last brace. Separate
// balance, Google-project, and HTML classifiers inspect wording or prefixes
// for caller-owned failure handling; their matches describe response evidence
// rather than prove provider state.

// ResponseIndicatesInsufficientBalance reports whether the body contains a
// supported balance-error phrase. It lowercases raw text and accepts Chinese or
// English wording anywhere in the body; empty input returns false.
func ResponseIndicatesInsufficientBalance(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	s := strings.ToLower(string(body))
	return strings.Contains(s, "余额不足") ||
		strings.Contains(s, "insufficient balance") ||
		strings.Contains(s, "insufficient_balance") ||
		strings.Contains(s, "insufficient_credit") ||
		strings.Contains(s, "balance is not enough") ||
		strings.Contains(s, "no enough balance")
}

// ExtractErrorMessage selects the message used by upstream diagnostics and
// failure classification. It first reads error.message; when its trimmed
// contents begin with an object, a nonblank inner error.message takes
// precedence over that outer string. Otherwise the original selected text,
// including surrounding whitespace, is returned.
//
// Absent nested messages fall through to detail and then message. Path
// extraction does not require complete JSON validation, so callers apply any
// logging redaction and trust rules to the returned text.
func ExtractErrorMessage(body []byte) string {
	// Compatible error envelopes can wrap the useful message in another JSON
	// string. Read its nested message before returning the wrapper text to diagnostics.
	if m := gjson.GetBytes(body, "error.message").String(); strings.TrimSpace(m) != "" {
		inner := strings.TrimSpace(m)
		// A leading object is the signal for the encoded-error compatibility path;
		// retain the outer message when no nonblank inner message can be extracted.
		if strings.HasPrefix(inner, "{") {
			if innerMsg := gjson.Get(inner, "error.message").String(); strings.TrimSpace(innerMsg) != "" {
				return innerMsg
			}
		}
		return m
	}

	// The internal ChatGPT response shape uses detail. Keep that text available
	// when a compatible response supplies no usable nested error message.
	if d := gjson.GetBytes(body, "detail").String(); strings.TrimSpace(d) != "" {
		return d
	}

	// Top-level message is the last response field inspected so generic gateway
	// text remains available after both provider-specific message paths are absent.
	return gjson.GetBytes(body, "message").String()
}

// ExtractErrorCode selects a trimmed error.code for retry and diagnostic
// callers. A nonblank outer code wins before the helper examines a JSON-
// looking error.message string. If direct inner extraction finds no code, it
// also tries that string through its last closing brace, allowing an encoded
// object followed by other text to be inspected.
//
// Missing codes return empty. Extraction is best effort and uses gjson paths
// without validating the entire response or the embedded message as a JSON
// document.
func ExtractErrorCode(body []byte) string {
	if code := strings.TrimSpace(gjson.GetBytes(body, "error.code").String()); code != "" {
		return code
	}

	inner := strings.TrimSpace(gjson.GetBytes(body, "error.message").String())
	if !strings.HasPrefix(inner, "{") {
		return ""
	}

	if code := strings.TrimSpace(gjson.Get(inner, "error.code").String()); code != "" {
		return code
	}

	// An encoded object may be followed by diagnostic text. Retry the prefix
	// ending at its last brace before treating the upstream code as absent.
	if lastBrace := strings.LastIndex(inner, "}"); lastBrace >= 0 {
		if code := strings.TrimSpace(gjson.Get(inner[:lastBrace+1], "error.code").String()); code != "" {
			return code
		}
	}

	return ""
}

// IsGoogleProjectConfigError reports whether a lowercase message contains the
// recognized project-resource phrase. Callers lowercase the message first and
// combine this wording with status and request context before choosing
// recovery.
func IsGoogleProjectConfigError(lowerMsg string) bool {
	// The response wording alone does not establish whether the project is
	// actually invalid.
	return strings.Contains(lowerMsg, "invalid project resource name")
}

// IsHTMLResponse reports whether trimmed response text starts with a doctype
// or html tag. Matching ignores case; empty, JSON, and XML-prefixed inputs
// return false unless their leading text matches those prefixes.
func IsHTMLResponse(body []byte) bool {
	trimmed := strings.TrimSpace(strings.ToLower(string(body)))
	return strings.HasPrefix(trimmed, "<!doctype html") ||
		strings.HasPrefix(trimmed, "<html")
}

// requestRateLimitMarkers and quotaMarkers separate a short request-rate
// rejection from exhausted quota or balance wording.
var (
	requestRateLimitMarkers = []string{
		"速率限制", "请求频率", "访问频率", "请求过于频繁", "请求太频繁",
		"too many requests", "rate limit exceeded", "rate_limit_exceeded", "ratelimit exceeded",
	}
	quotaMarkers = []string{"额度", "已用尽", "用完", "quota", "usage limit", "insufficient", "balance"}
)

// ResponseIndicatesRequestRateLimit reports request-frequency wording in a
// body that mentions neither quota nor balance. A body mixing both returns
// false, because an exhausted quota needs the longer cooldown.
func ResponseIndicatesRequestRateLimit(body []byte) bool {
	text := strings.ToLower(string(body))
	contains := func(marker string) bool { return strings.Contains(text, marker) }
	return slices.ContainsFunc(requestRateLimitMarkers, contains) && !slices.ContainsFunc(quotaMarkers, contains)
}

// IsCloudflareBlock reports Cloudflare's 1010 edge rejection, in plain text or
// at any depth of a JSON body. A bare numeric 1010 counts only beside
// cloudflare_error, since another service may use the same number.
func IsCloudflareBlock(body []byte) bool {
	var payload any
	if json.Unmarshal(body, &payload) == nil {
		return containsCloudflareBlock(payload)
	}
	return strings.Contains(strings.ToLower(string(body)), "error code: 1010")
}

// containsCloudflareBlock searches decoded JSON for the 1010 evidence.
func containsCloudflareBlock(value any) bool {
	switch node := value.(type) {
	case map[string]any:
		if name, _ := node["error_name"].(string); strings.EqualFold(strings.TrimSpace(name), "browser_signature_banned") {
			return true
		}
		if edge, _ := node["cloudflare_error"].(bool); edge && (isCloudflareBlockCode(node["code"]) || isCloudflareBlockCode(node["error_code"])) {
			return true
		}
		for _, child := range node {
			if containsCloudflareBlock(child) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(node, containsCloudflareBlock)
	}
	return false
}

// isCloudflareBlockCode accepts the numeric and string forms of code 1010.
func isCloudflareBlockCode(value any) bool {
	switch code := value.(type) {
	case float64:
		return code == 1010
	case string:
		return strings.TrimSpace(code) == "1010"
	}
	return false
}
