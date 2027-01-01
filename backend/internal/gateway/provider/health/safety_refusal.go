package health

import (
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/grok"
)

// safety_refusal.go names upstream errors that refuse the content of a request.
// Its result is stored as evidence for administrators. Retry and health policy
// use the narrower rules in failure_scope.go.

// Markers are lowercase fragments of an error code, type or message.
var (
	// safetyRefusalCodes maps a code or type fragment to its category.
	safetyRefusalCodes = []struct{ marker, category string }{
		{"moderation_blocked", "moderation_blocked"},
		{"content_filter", "content_filter"},
		{"contentfilter", "content_filter"},
		{"guardrail_intervened", "content_filter"},
		{"content_policy", "content_policy"},
		{"responsibleaipolicyviolation", "content_policy"},
		{"safety_violation", "content_policy"},
		{"safeguard", "safeguard"},
	}

	// safeguardTopics names the harm that Claude safeguards mention. The first
	// match wins.
	safeguardTopics = []struct{ marker, category string }{
		{"frontier_llm", "frontier_llm"},
		{"frontier-llm", "frontier_llm"},
		{"reasoning_extraction", "reasoning_extraction"},
		{"internal reasoning", "reasoning_extraction"},
		{"cryptanalysis", "cryptanalysis"},
		{"cyber", "cyber"},
		{"bio-related", "bio"},
		{"details: bio", "bio"},
		{"general_harms", "general_harms"},
	}

	// safeguardMessages identify a Claude or Bedrock safeguard.
	safeguardMessages = []string{
		"-related safeguards", "triggered safeguards", "safeguards flagged", "by safeguards",
		"_extraction safeguards", "claude's internal reasoning", "cyber verification program",
		"anthropic's usage policy", "anthropic's acceptable use policy", "anthropic.com/legal/aup",
		"content filtering policy", "guardrail intervened", "blocked by guardrail",
	}

	// policyMessages identify a content refusal by any provider.
	policyMessages = []string{
		"flagged as potentially violating", "prompt was flagged", "request was flagged",
		"violating our usage polic", "violates our usage polic", "violate our usage polic",
		"violates our acceptable use policy", "violate our acceptable use policy",
		"safety system", "content policy", "content management policy", "safety policy",
		"access to this content for safety reasons",
	}

	// nonContentMessages name account, region and parameter errors whose text can
	// also mention a policy.
	nonContentMessages = []string{
		"organization has been disabled", "credit balance", "identity verification is required",
		"ip address", "access policy", "network policy", "not supported", "not available in your",
		"data retention policy", "account policy", "organization policy", "does not exist",
		"unknown parameter", "unsupported parameter", "invalid parameter", "invalid value", "invalid schema",
	}
)

// SafetyRefusal describes one upstream refusal of request content.
type SafetyRefusal struct {
	Category string // stable refusal category
	Type     string // upstream error type
	Code     string // upstream error code
	Message  string // upstream error text
}

// ParseSafetyRefusal reports whether an upstream error refused the content of a
// request. Status is the HTTP status, or 200 for an error inside a stream. A code
// decides first; a message counts only when no parameter is blamed and the text
// is not about the account, region or request format. OpenAI and Grok cyber
// rejections return false because the Cyber warning flow records them.
func ParseSafetyRefusal(platform string, status int, body []byte) (SafetyRefusal, bool) {
	if len(body) == 0 || status >= 300 && status != http.StatusBadRequest && status != http.StatusForbidden {
		return SafetyRefusal{}, false
	}
	fault := gjson.GetBytes(body, "error")
	if nested := gjson.GetBytes(body, "response.error"); nested.IsObject() {
		fault = nested
	}
	refusal := SafetyRefusal{
		Type:    strings.TrimSpace(fault.Get("type").String()),
		Code:    strings.TrimSpace(fault.Get("code").String()),
		Message: strings.TrimSpace(fault.Get("message").String()),
	}
	if refusal.Message == "" {
		refusal.Message = strings.TrimSpace(upstream.ExtractErrorMessage(body))
	}
	message := strings.ToLower(refusal.Message)
	if (platform == capability.PlatformOpenAI || platform == capability.PlatformGrok) && IsOpenAICyberWarningPayload(body, refusal.Message) {
		return SafetyRefusal{}, false
	}

	marker := strings.ToLower(refusal.Code + " " + refusal.Type)
	for _, code := range safetyRefusalCodes {
		if strings.Contains(marker, code.marker) {
			refusal.Category = code.category
			break
		}
	}
	if refusal.Category == "" && platform == capability.PlatformGrok && grok.IsGrokContentPolicyRejection(status, body) {
		refusal.Category = "content_policy"
	}
	if refusal.Category == "" {
		if fault.Get("param").String() != "" || containsAny(message, nonContentMessages) {
			return SafetyRefusal{}, false
		}
		switch {
		case containsAny(message, safeguardMessages):
			refusal.Category = "safeguard"
		case strings.EqualFold(refusal.Code, "invalid_prompt") && containsAny(message, policyMessages):
			refusal.Category = "invalid_prompt"
		case containsAny(message, policyMessages):
			refusal.Category = "content_policy"
		default:
			return SafetyRefusal{}, false
		}
	}
	if refusal.Category == "safeguard" {
		for _, topic := range safeguardTopics {
			if strings.Contains(message, topic.marker) {
				refusal.Category = topic.category
				break
			}
		}
	}
	return refusal, true
}

// containsAny reports whether text contains one of the fragments.
func containsAny(text string, fragments []string) bool {
	for _, fragment := range fragments {
		if strings.Contains(text, fragment) {
			return true
		}
	}
	return false
}
