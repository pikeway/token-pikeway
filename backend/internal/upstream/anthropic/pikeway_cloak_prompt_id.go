package anthropic

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// pikeway_cloak_prompt_id.go derives deterministic, credential- and session-scoped Claude prompt IDs and applies them to billing and header carriers.
// A prompt ID stays stable across turns of one conversation prefix on one credential while differing across
// credentials and sessions, and can be mirrored between cc_prompt_id and x-claude-code-prompt-id.

const (
	claudeCloakBillingMarkerPrefix    = "x-anthropic-billing-header:"
	claudeCloakPromptIDHeaderName     = "x-claude-code-prompt-id"
	claudeCloakPromptIDTagKey         = "cc_prompt_id="
	claudeCloakContextReminderOpen    = "<system-reminder>"
	claudeCloakContextReminderClose   = "</system-reminder>"
	claudeCloakDateReminderTextPrefix = "<system-reminder>\nAs you answer the user's questions, you can use the following context:\n# currentDate\nToday's date is "
)

// DeriveClaudeCloakPromptID returns a deterministic RFC 4122 UUIDv4 prompt ID from credential scope, session ID, and message text.
// The seed layout matches upstream: "cpa:prompt:" + credScope + NUL + sessionID + NUL + messageText.
func DeriveClaudeCloakPromptID(credScope, sessionID, messageText string) string {
	return claudeCloakDeterministicUUIDv4("cpa:prompt:" + credScope + "\x00" + sessionID + "\x00" + messageText)
}

// DeriveClaudeCloakRequestPromptID derives a prompt ID for an unconfirmed cloak request body on one credential.
// It uses the same credential-scoped session identity as DeriveClaudeCloakSessionUUID and anchors message text on
// the first user message, so multi-turn requests with appended history retain the same prompt ID. Unlike the
// session helper's random fallback, an empty identity maps to an empty session component to remain deterministic.
func DeriveClaudeCloakRequestPromptID(in ClaudeCloakCredentialInput, headers http.Header, body []byte) string {
	cleanHeaders, cleanBody, _ := claudeCloakStripUnconfirmedSessionSignals(headers, body, nil)
	identity := claudeCloakSessionIdentity(cleanHeaders, cleanBody, nil)
	credScope := ClaudeCloakCredentialScope(in)
	sessionComponent := ""
	if identity != "" {
		sessionComponent = claudeCloakScopedSessionUUID(credScope, identity)
	}
	return DeriveClaudeCloakPromptID(credScope, sessionComponent, ClaudeCloakFirstUserMessageText(body))
}

// ClaudeCloakFirstUserMessageText returns the billing fingerprint message text anchored on the first user message.
// String content is returned whole. Array content selects the first text block that is neither a currentDate
// reminder nor a context system-reminder block. Bodies without a user message return empty.
func ClaudeCloakFirstUserMessageText(body []byte) string {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return ""
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return ""
	}
	content := gjson.Result{}
	found := false
	messages.ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("role").String() != "user" {
			return true
		}
		content = msg.Get("content")
		found = true
		return false
	})
	if !found {
		return ""
	}
	if content.Type == gjson.String {
		return content.String()
	}
	if !content.IsArray() {
		return ""
	}
	text := ""
	content.ForEach(func(_, part gjson.Result) bool {
		if part.Get("type").String() != "text" {
			return true
		}
		candidate := part.Get("text").String()
		if !claudeCloakIsCurrentDateReminder(candidate) && !claudeCloakIsContextReminder(candidate) {
			text = candidate
			return false
		}
		return true
	})
	return text
}

// SetClaudeCloakPromptIDHeader writes promptID on the caller-owned header map under the lowercase wire key,
// removing all existing case spellings of x-claude-code-prompt-id. Nil maps or empty prompt IDs are no-ops.
func SetClaudeCloakPromptIDHeader(h http.Header, promptID string) {
	claudeCloakWriteSingleHeaderValue(h, claudeCloakPromptIDHeaderName, promptID)
}

// UpsertClaudeCloakBillingPromptID writes or replaces cc_prompt_id in billing attribution text within body.
// It updates array system blocks and string-form billing system text, preserves all non-billing text and messages,
// and returns body unchanged when promptID is empty or no billing attribution block exists.
func UpsertClaudeCloakBillingPromptID(body []byte, promptID string) []byte {
	promptID = strings.TrimSpace(promptID)
	if len(body) == 0 || promptID == "" {
		return body
	}
	updated := body
	system := gjson.GetBytes(body, "system")
	switch {
	case system.IsArray():
		idx := 0
		system.ForEach(func(_, item gjson.Result) bool {
			text := item.Get("text")
			if text.Type == gjson.String {
				raw := text.String()
				if strings.HasPrefix(raw, claudeCloakBillingMarkerPrefix) {
					next := claudeCloakUpsertBillingTag(raw, claudeCloakPromptIDTagKey, promptID)
					if next != raw {
						if b, err := sjson.SetBytes(updated, "system."+strconv.Itoa(idx)+".text", next); err == nil {
							updated = b
						}
					}
				}
			}
			idx++
			return true
		})
	case system.Type == gjson.String:
		raw := system.String()
		if strings.HasPrefix(raw, claudeCloakBillingMarkerPrefix) {
			next := claudeCloakUpsertBillingTag(raw, claudeCloakPromptIDTagKey, promptID)
			if next != raw {
				if b, err := sjson.SetBytes(updated, "system", next); err == nil {
					updated = b
				}
			}
		}
	}
	return updated
}

func claudeCloakIsContextReminder(text string) bool {
	return strings.HasPrefix(text, claudeCloakContextReminderOpen) && strings.Contains(text, claudeCloakContextReminderClose)
}

func claudeCloakIsCurrentDateReminder(text string) bool {
	return strings.HasPrefix(text, claudeCloakDateReminderTextPrefix)
}

func claudeCloakUpsertBillingTag(text, tagKey, value string) string {
	replacement := tagKey + value
	searchFrom := len(claudeCloakBillingMarkerPrefix)
	for searchFrom < len(text) {
		rel := strings.Index(text[searchFrom:], tagKey)
		if rel < 0 {
			break
		}
		start := searchFrom + rel
		prev := text[start-1]
		if prev == ':' || prev == ';' || prev == ' ' || prev == '\t' || prev == '\n' {
			end := start + len(tagKey)
			for end < len(text) && !claudeCloakIsBillingTokenDelimiter(text[end]) {
				end++
			}
			return text[:start] + replacement + text[end:]
		}
		searchFrom = start + len(tagKey)
	}
	lineEnd := strings.IndexByte(text, '\n')
	if lineEnd < 0 {
		lineEnd = len(text)
	}
	return text[:lineEnd] + " " + replacement + ";" + text[lineEnd:]
}

func claudeCloakWriteSingleHeaderValue(h http.Header, name, value string) {
	if h == nil || value == "" {
		return
	}
	for key := range h {
		if strings.EqualFold(key, name) {
			delete(h, key)
		}
	}
	h[name] = []string{value}
}

func claudeCloakIsBillingTokenDelimiter(c byte) bool {
	switch c {
	case ';', ' ', '\t', '\r', '\n':
		return true
	}
	return false
}
