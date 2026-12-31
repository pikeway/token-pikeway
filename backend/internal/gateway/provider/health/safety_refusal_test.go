package health

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseSafetyRefusal checks which upstream errors count as a refusal of the
// request content and how each one is categorized.
func TestParseSafetyRefusal(t *testing.T) {
	for _, test := range []struct {
		name, platform string
		status         int
		body, category string // an empty category expects no refusal
	}{
		{"code", "openai", 400, `{"error":{"code":"content_policy_violation","message":"no","param":"prompt"}}`, "content_policy"},
		{"stream failure", "openai", 200, `{"type":"response.failed","response":{"error":{"code":"content_filter","message":"no"}}}`, "content_filter"},
		{"flagged prompt", "openai", 400, `{"error":{"code":"invalid_prompt","message":"Invalid prompt: your prompt was flagged as potentially violating our usage policy."}}`, "invalid_prompt"},
		{"malformed prompt", "openai", 400, `{"error":{"code":"invalid_prompt","message":"messages must contain the word json"}}`, ""},
		{"claude topic", "anthropic", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"This request triggered cyber-related safeguards"}}`, "cyber"},
		{"claude policy", "bedrock", 400, `{"message":"Output blocked by content filtering policy"}`, "safeguard"},
		{"grok", "grok", 403, `{"code":"content_policy_violation","error":"Content violates usage guidelines."}`, "content_policy"},
		{"openai cyber is recorded elsewhere", "openai", 400, `{"error":{"code":"cyber_policy","message":"safety system"}}`, ""},
		{"account policy", "anthropic", 403, `{"error":{"message":"Your organization has been disabled for violating our usage policy"}}`, ""},
		{"parameter", "openai", 400, `{"error":{"param":"tools","message":"content policy field is wrong"}}`, ""},
		{"server failure", "openai", 503, `{"error":{"code":"content_filter","message":"no"}}`, ""},
		{"ordinary error", "openai", 400, `{"error":{"message":"bad request"}}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			refusal, refused := ParseSafetyRefusal(test.platform, test.status, []byte(test.body))
			require.Equal(t, test.category != "", refused)
			require.Equal(t, test.category, refusal.Category)
		})
	}
}
