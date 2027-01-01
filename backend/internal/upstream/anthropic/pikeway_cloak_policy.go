package anthropic

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	pikewayClaudeCloakHelperShapeNone = iota
	pikewayClaudeCloakHelperShapeMinimal
	pikewayClaudeCloakHelperShapeStructured
	pikewayClaudeCloakHelperShapeTitle280

	pikewayClaudeCloakHelperModel       = "claude-haiku-4-5-20251001"
	pikewayClaudeCloakDefaultPkgVersion = "0.112.1"
	pikewayClaudeCloakDefaultRuntimeVer = "v26.3.0"
	pikewayClaudeCloakSessionHeaderName = "X-Claude-Code-Session-Id"
)

var (
	pikewayClaudeCloakUserAgentDetailsRe = regexp.MustCompile(`(?i)^claude-cli/\S+\s+\(external,\s*([^,)]+)(?:,\s*agent-sdk/([^,)]+))?`)
	pikewayClaudeCloakNativeUARe         = regexp.MustCompile(`(?i)^claude-cli/[0-9]+\.[0-9]+\.[0-9]+\s+\(external,\s*[^,)]+(?:,\s*agent-sdk/[0-9]+\.[0-9]+\.[0-9]+)?\)$`)
	pikewayClaudeCloakCLIVersionRe       = regexp.MustCompile(`^claude-cli/(\d+)\.(\d+)\.(\d+)`)
	pikewayClaudeCloakDeviceIDRe         = regexp.MustCompile(`^[a-f0-9]{64}$`)

	pikewayClaudeCloakHelperBetaShapes = map[string]int{
		pikewayClaudeCloakHelperBetaProfile(true):  pikewayClaudeCloakHelperShapeMinimal,
		pikewayClaudeCloakHelperBetaProfile(false): pikewayClaudeCloakHelperShapeMinimal,
		pikewayClaudeCloakHelperBetaProfile(true,
			"advisor-tool-2026-03-01",
			"structured-outputs-2025-12-15",
			"cache-diagnosis-2026-04-07",
		): pikewayClaudeCloakHelperShapeStructured,
		pikewayClaudeCloakHelperBetaProfile(true,
			"structured-outputs-2025-12-15",
			"fallback-credit-2026-06-01",
		): pikewayClaudeCloakHelperShapeStructured,
		pikewayClaudeCloakHelperBetaProfile(true,
			"structured-outputs-2025-12-15",
		): pikewayClaudeCloakHelperShapeStructured,
		pikewayClaudeCloakHelperBetaProfile(false,
			"structured-outputs-2025-12-15",
		): pikewayClaudeCloakHelperShapeStructured,
		pikewayClaudeCloakHelperBetaProfile(true,
			"structured-outputs-2025-12-15",
			"server-side-fallback-2026-06-01",
			"fallback-credit-2026-06-01",
			"cache-diagnosis-2026-04-07",
		): pikewayClaudeCloakHelperShapeTitle280,
	}
)

// ClaudeCloakPolicyInput carries inputs for ShouldDefaultOAuthCloak.
// pikeway_cloak_policy.go ports CLIProxyAPI commit 4332048dda: unconfirmed OAuth
// credentials default to cloaking even for direct Anthropic Messages requests
// (removing the direct Messages passthrough bypass), and measured native Haiku
// helper detection supports the Claude Code 2.1.280 title helper payload and
// exact beta profile.

type ClaudeCloakPolicyInput struct {
	// BaseURL is the target upstream base URL. It is recorded for caller
	// diagnostics; post-4332048dda CPA does not exempt Anthropic or custom base
	// URLs from default OAuth cloaking.
	BaseURL string
	// TokenType is the credential kind ("oauth" for OAuth access tokens).
	TokenType string
	// ConfirmedClaudeCode reports that the caller is an already-confirmed native
	// Claude Code client (or a verified measured helper profile).
	ConfirmedClaudeCode bool
	// CallerUserAgent is the downstream User-Agent. A third-party UA does not
	// prevent default OAuth cloaking; it is not used to exempt a request.
	CallerUserAgent string
	// DirectMessages reports a native Claude Messages caller (as opposed to a
	// translated OpenAI/Gemini caller). Direct Messages is no longer exempt.
	DirectMessages bool
	// CloakMode is the configured cloak mode: "", "auto", "always", or "never".
	CloakMode string
	// CloakConfigured reports explicit cloak configuration on the group/auth.
	CloakConfigured bool
	// ProfileClaudeCodeCLI reports explicit fingerprint-profile claude-code-cli
	// on the credential. OAuth tokens imply it automatically.
	ProfileClaudeCodeCLI bool
}

// ShouldDefaultOAuthCloak reports whether a Messages request should be cloaked
// under CPA's default post-4332048dda wire policy (resolveClaudeWirePolicy in
// claude_executor_cloaking.go):
//   - Confirmed native Claude Code is never cloaked (returns false even for
//     cloak_mode "always").
//   - cloak_mode "never" disables cloaking; "always" enables it for unconfirmed
//     callers.
//   - Default/"auto" cloaks when ProfileClaudeCodeCLI is true (which is implied
//     by tokenType == "oauth") or explicit cloak settings exist. Unlike pre-
//     4332048dda, direct Messages OAuth requests on an Anthropic base URL are
//     NOT bypassed: they cloak by default just like translated callers.
func ShouldDefaultOAuthCloak(in ClaudeCloakPolicyInput) bool {
	if in.ConfirmedClaudeCode {
		return false
	}
	profileCLI := in.ProfileClaudeCodeCLI || strings.EqualFold(strings.TrimSpace(in.TokenType), "oauth")
	cloak := profileCLI || in.CloakConfigured
	switch strings.ToLower(strings.TrimSpace(in.CloakMode)) {
	case "always":
		return true
	case "never":
		return false
	default:
		return cloak
	}
}

// IsClaudeCloakTitle280HelperBody reports whether payload matches the measured
// Claude Code 2.1.280 non-streaming Haiku title helper body shape: exact top-level
// key order [model, max_tokens, messages, metadata, output_config], model
// claude-haiku-4-5-20251001, numeric max_tokens literal "80", single user message
// with string content and exact keys [role, content], and exact output_config
// json_schema format with schema {"type":"object"} (no extra keys in these
// objects).
func IsClaudeCloakTitle280HelperBody(payload []byte) bool {
	return pikewayClaudeCloakMeasuredHelperBodyShape(payload) == pikewayClaudeCloakHelperShapeTitle280
}

// IsClaudeCloakMeasuredHelperRequest reports whether a request matches CPA's
// measured native Haiku helper profile (minimal 2.1.220, structured, or 2.1.280
// title shape) with exact beta-profile/body-shape pairing, so callers can mark
// confirmedClaudeCode=true and avoid cloaking those helpers. Transport envelope
// headers and default device baseline tuple (claude-cli/2.1.280, sdk 0.112.1,
// node v26.3.0) are checked as in source 4332048dda; countTokens requests are
// never helper-matched.
func IsClaudeCloakMeasuredHelperRequest(headers http.Header, payload []byte, countTokens bool) bool {
	if countTokens {
		return false
	}
	ua := pikewayClaudeCloakHeaderValue(headers, "User-Agent")
	entrypoint := ""
	if m := pikewayClaudeCloakUserAgentDetailsRe.FindStringSubmatch(strings.TrimSpace(ua)); len(m) >= 2 {
		entrypoint = strings.ToLower(strings.TrimSpace(m[1]))
	}
	metadataUserID := gjson.GetBytes(payload, "metadata.user_id")
	metaOK := metadataUserID.Exists() && metadataUserID.Type == gjson.String && pikewayClaudeCloakValidHelperUserID(metadataUserID.String())
	if entrypoint != "cli" || pikewayClaudeCloakHeaderHasBeta(headers, "claude-code-20250219") ||
		pikewayClaudeCloakHeaderValue(headers, "X-App") != "cli" || !pikewayClaudeCloakPlausibleUA(ua) || !metaOK {
		return false
	}
	shape := pikewayClaudeCloakHelperBetaShapes[pikewayClaudeCloakNormalizedBetaHeader(headers)]
	if shape == pikewayClaudeCloakHelperShapeNone || pikewayClaudeCloakMeasuredHelperBodyShape(payload) != shape {
		return false
	}
	if !pikewayClaudeCloakHelperHeadersMatch(headers) {
		return false
	}
	return pikewayClaudeCloakHelperSessionMatches(headers, payload)
}

func pikewayClaudeCloakHelperBetaProfile(redactThinking bool, trailing ...string) string {
	betas := []string{"oauth-2025-04-20", "interleaved-thinking-2025-05-14"}
	if redactThinking {
		betas = append(betas, "redact-thinking-2026-02-12")
	}
	betas = append(betas,
		"thinking-token-count-2026-05-13",
		"context-management-2025-06-27",
		"prompt-caching-scope-2026-01-05",
	)
	betas = append(betas, trailing...)
	return strings.Join(betas, ",")
}

func pikewayClaudeCloakHeaderValue(headers http.Header, name string) string {
	if headers == nil {
		return ""
	}
	if value := headers.Get(name); value != "" {
		return value
	}
	keys := make([]string, 0, 1)
	for key := range headers {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if len(headers[key]) > 0 {
			return headers[key][0]
		}
	}
	return ""
}

func pikewayClaudeCloakHeaderHasBeta(headers http.Header, want string) bool {
	for key, values := range headers {
		if !strings.EqualFold(key, "Anthropic-Beta") {
			continue
		}
		for _, value := range values {
			for beta := range strings.SplitSeq(value, ",") {
				if strings.TrimSpace(beta) == want {
					return true
				}
			}
		}
	}
	return false
}

func pikewayClaudeCloakNormalizedBetaHeader(headers http.Header) string {
	if headers == nil {
		return ""
	}
	values := headers.Values("Anthropic-Beta")
	if len(values) == 0 {
		keys := make([]string, 0, 2)
		for key := range headers {
			if strings.EqualFold(key, "Anthropic-Beta") {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			values = append(values, headers[key]...)
		}
	}
	betas := make([]string, 0, 12)
	for _, value := range values {
		for beta := range strings.SplitSeq(value, ",") {
			if beta = strings.TrimSpace(beta); beta != "" {
				betas = append(betas, beta)
			}
		}
	}
	return strings.Join(betas, ",")
}

func pikewayClaudeCloakPlausibleUA(ua string) bool {
	ua = strings.TrimSpace(ua)
	if !pikewayClaudeCloakNativeUARe.MatchString(ua) {
		return false
	}
	m := pikewayClaudeCloakCLIVersionRe.FindStringSubmatch(ua)
	if len(m) != 4 {
		return false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	patch, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	// Default baseline is 2.1.280: same major/minor line with patch >= baseline.
	return major == 2 && minor == 1 && patch >= 280
}

func pikewayClaudeCloakValidHelperUserID(userID string) bool {
	var value struct {
		DeviceID    string `json:"device_id"`
		AccountUUID string `json:"account_uuid"`
		SessionID   string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(userID), &value); err != nil {
		return false
	}
	if !pikewayClaudeCloakDeviceIDRe.MatchString(value.DeviceID) {
		return false
	}
	if _, err := uuid.Parse(value.SessionID); err != nil {
		return false
	}
	if value.AccountUUID == "" {
		return true
	}
	_, err := uuid.Parse(value.AccountUUID)
	return err == nil
}

func pikewayClaudeCloakJSONObjectExactKeys(raw []byte, want []string) bool {
	if !json.Valid(raw) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return false
	}
	keyIndex := 0
	for decoder.More() {
		token, errTok := decoder.Token()
		if errTok != nil {
			return false
		}
		key, okKey := token.(string)
		if !okKey || keyIndex >= len(want) || key != want[keyIndex] {
			return false
		}
		keyIndex++
		var value json.RawMessage
		if errVal := decoder.Decode(&value); errVal != nil {
			return false
		}
	}
	closing, errClose := decoder.Token()
	return errClose == nil && closing == json.Delim('}') && keyIndex == len(want)
}

func pikewayClaudeCloakMeasuredHelperBodyShape(payload []byte) int {
	minimalKeys := []string{"model", "max_tokens", "messages", "metadata"}
	structuredKeys := []string{"model", "messages", "system", "tools", "metadata", "max_tokens", "thinking", "temperature", "output_config", "stream"}
	title280Keys := []string{"model", "max_tokens", "messages", "metadata", "output_config"}
	var shape int
	switch {
	case pikewayClaudeCloakJSONObjectExactKeys(payload, minimalKeys):
		shape = pikewayClaudeCloakHelperShapeMinimal
	case pikewayClaudeCloakJSONObjectExactKeys(payload, structuredKeys):
		shape = pikewayClaudeCloakHelperShapeStructured
	case pikewayClaudeCloakJSONObjectExactKeys(payload, title280Keys):
		shape = pikewayClaudeCloakHelperShapeTitle280
	default:
		return pikewayClaudeCloakHelperShapeNone
	}

	maxTokens := gjson.GetBytes(payload, "max_tokens")
	if gjson.GetBytes(payload, "model").String() != pikewayClaudeCloakHelperModel || maxTokens.Type != gjson.Number {
		return pikewayClaudeCloakHelperShapeNone
	}
	messages := gjson.GetBytes(payload, "messages")
	if !messages.IsArray() || len(messages.Array()) != 1 {
		return pikewayClaudeCloakHelperShapeNone
	}
	message := messages.Get("0")
	if !pikewayClaudeCloakJSONObjectExactKeys([]byte(message.Raw), []string{"role", "content"}) ||
		message.Get("role").String() != "user" {
		return pikewayClaudeCloakHelperShapeNone
	}

	if shape == pikewayClaudeCloakHelperShapeMinimal {
		if maxTokens.Raw != "1" || message.Get("content").Type != gjson.String {
			return pikewayClaudeCloakHelperShapeNone
		}
		return shape
	}
	if shape == pikewayClaudeCloakHelperShapeTitle280 {
		outputConfig := gjson.GetBytes(payload, "output_config")
		format := outputConfig.Get("format")
		schema := format.Get("schema")
		if maxTokens.Raw != "80" ||
			message.Get("content").Type != gjson.String ||
			!pikewayClaudeCloakJSONObjectExactKeys([]byte(outputConfig.Raw), []string{"format"}) ||
			!pikewayClaudeCloakJSONObjectExactKeys([]byte(format.Raw), []string{"type", "schema"}) ||
			format.Get("type").String() != "json_schema" ||
			!pikewayClaudeCloakJSONObjectExactKeys([]byte(schema.Raw), []string{"type"}) ||
			schema.Get("type").String() != "object" {
			return pikewayClaudeCloakHelperShapeNone
		}
		return shape
	}

	content := message.Get("content")
	if !content.IsArray() || len(content.Array()) != 1 {
		return pikewayClaudeCloakHelperShapeNone
	}
	contentBlock := content.Get("0")
	if !pikewayClaudeCloakJSONObjectExactKeys([]byte(contentBlock.Raw), []string{"type", "text"}) ||
		contentBlock.Get("type").String() != "text" {
		return pikewayClaudeCloakHelperShapeNone
	}
	if !pikewayClaudeCloakHelperSystemMatches(gjson.GetBytes(payload, "system")) {
		return pikewayClaudeCloakHelperShapeNone
	}
	if tools := gjson.GetBytes(payload, "tools"); !tools.IsArray() || len(tools.Array()) != 0 {
		return pikewayClaudeCloakHelperShapeNone
	}
	thinking := gjson.GetBytes(payload, "thinking")
	outputConfig := gjson.GetBytes(payload, "output_config")
	if !pikewayClaudeCloakJSONObjectExactKeys([]byte(thinking.Raw), []string{"type"}) ||
		thinking.Get("type").String() != "disabled" {
		return pikewayClaudeCloakHelperShapeNone
	}
	format := outputConfig.Get("format")
	schema := format.Get("schema")
	properties := schema.Get("properties")
	titleProperty := properties.Get("title")
	required := schema.Get("required")
	additionalProperties := schema.Get("additionalProperties")
	if !pikewayClaudeCloakJSONObjectExactKeys([]byte(outputConfig.Raw), []string{"format"}) ||
		!pikewayClaudeCloakJSONObjectExactKeys([]byte(format.Raw), []string{"type", "schema"}) ||
		format.Get("type").String() != "json_schema" ||
		!pikewayClaudeCloakJSONObjectExactKeys([]byte(schema.Raw), []string{"type", "properties", "required", "additionalProperties"}) ||
		schema.Get("type").String() != "object" ||
		!pikewayClaudeCloakJSONObjectExactKeys([]byte(properties.Raw), []string{"title"}) ||
		!pikewayClaudeCloakJSONObjectExactKeys([]byte(titleProperty.Raw), []string{"type"}) ||
		titleProperty.Get("type").String() != "string" ||
		!required.IsArray() || len(required.Array()) != 1 || required.Get("0").String() != "title" ||
		additionalProperties.Type != gjson.False {
		return pikewayClaudeCloakHelperShapeNone
	}
	temperature := gjson.GetBytes(payload, "temperature")
	if maxTokens.Raw != "32000" ||
		temperature.Raw != "1" ||
		gjson.GetBytes(payload, "stream").Type != gjson.True {
		return pikewayClaudeCloakHelperShapeNone
	}
	return shape
}

func pikewayClaudeCloakHelperSystemMatches(system gjson.Result) bool {
	if !system.IsArray() || len(system.Array()) != 3 {
		return false
	}
	for _, block := range system.Array() {
		if !pikewayClaudeCloakJSONObjectExactKeys([]byte(block.Raw), []string{"type", "text"}) || block.Get("type").String() != "text" {
			return false
		}
	}
	billing := system.Get("0.text").String()
	identity := system.Get("1.text").String()
	return strings.HasPrefix(billing, "x-anthropic-billing-header:") && pikewayClaudeCloakMeasuredBillingCCH(billing) && strings.HasPrefix(identity, "You are Claude Code")
}

func pikewayClaudeCloakMeasuredBillingCCH(billing string) bool {
	marker := strings.Index(billing, " cch=")
	if marker < 0 {
		return false
	}
	valueStart := marker + len(" cch=")
	valueEnd := valueStart + 5
	if valueEnd >= len(billing) || billing[valueEnd] != ';' {
		return false
	}
	for _, character := range billing[valueStart:valueEnd] {
		decimal := character >= '0' && character <= '9'
		lowerHex := character >= 'a' && character <= 'f'
		if !decimal && !lowerHex {
			return false
		}
	}
	return true
}

func pikewayClaudeCloakHelperHeadersMatch(headers http.Header) bool {
	expected := map[string]string{
		"Accept":                  "application/json",
		"Content-Type":            "application/json",
		"X-Stainless-Lang":        "js",
		"X-Stainless-Runtime":     "node",
		"X-Stainless-Retry-Count": "0",
		"X-Stainless-Timeout":     "600",
		"Anthropic-Version":       "2023-06-01",
		"Anthropic-Dangerous-Direct-Browser-Access": "true",
	}
	for name, want := range expected {
		if pikewayClaudeCloakHeaderValue(headers, name) != want {
			return false
		}
	}
	for _, name := range []string{
		"X-Stainless-Package-Version",
		"X-Stainless-Runtime-Version",
		"X-Stainless-OS",
		"X-Stainless-Arch",
	} {
		if pikewayClaudeCloakHeaderValue(headers, name) == "" {
			return false
		}
	}
	m := pikewayClaudeCloakCLIVersionRe.FindStringSubmatch(strings.TrimSpace(pikewayClaudeCloakHeaderValue(headers, "User-Agent")))
	if len(m) != 4 || m[1] != "2" || m[2] != "1" || m[3] != "280" {
		return false
	}
	if pikewayClaudeCloakHeaderValue(headers, "X-Stainless-Package-Version") != pikewayClaudeCloakDefaultPkgVersion ||
		pikewayClaudeCloakHeaderValue(headers, "X-Stainless-Runtime-Version") != pikewayClaudeCloakDefaultRuntimeVer {
		return false
	}
	if pikewayClaudeCloakHeaderValue(headers, "X-Stainless-Async") != "" {
		return false
	}
	if pikewayClaudeCloakHeaderValue(headers, "Accept-Encoding") != "gzip, deflate, br, zstd" {
		return false
	}
	if requestID := pikewayClaudeCloakHeaderValue(headers, "X-Client-Request-Id"); requestID != "" {
		if _, err := uuid.Parse(requestID); err != nil {
			return false
		}
	}
	return true
}

func pikewayClaudeCloakHelperSessionMatches(headers http.Header, payload []byte) bool {
	metadata := gjson.GetBytes(payload, "metadata")
	if !metadata.IsObject() || !pikewayClaudeCloakJSONObjectExactKeys([]byte(metadata.Raw), []string{"user_id"}) {
		return false
	}
	userID := metadata.Get("user_id")
	if userID.Type != gjson.String || !pikewayClaudeCloakValidHelperUserID(userID.String()) {
		return false
	}
	identityRaw := []byte(userID.String())
	if !pikewayClaudeCloakJSONObjectExactKeys(identityRaw, []string{"device_id", "account_uuid", "session_id"}) &&
		!pikewayClaudeCloakJSONObjectExactKeys(identityRaw, []string{"device_id", "account_uuid", "session_id", "parent_session_id"}) {
		return false
	}
	return pikewayClaudeCloakHeaderValue(headers, pikewayClaudeCloakSessionHeaderName) == gjson.GetBytes(identityRaw, "session_id").String()
}
