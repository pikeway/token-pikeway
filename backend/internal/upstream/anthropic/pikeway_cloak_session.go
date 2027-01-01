package anthropic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	wire "github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
)

// pikeway_cloak_session.go derives credential-scoped Claude session UUIDv4 values anchored on the turn-1 conversation root.
// Confirmed native Claude Code callers keep their native session identity, while unconfirmed cloak callers derive a
// deterministic UUIDv4 scoped by credential and session signal without leaking caller session metadata.

const (
	claudeCloakSessionSeedDomain   = "cli-proxy-api\x00claude\x00agent-conversation\x00"
	claudeCloakMessageHashPrefix   = "msg:"
	claudeCloakSessionHashMaxBytes = 100
	claudeCloakMaxSessionLength    = 512
)

// ClaudeCloakCredentialInput carries the credential identity fields used to scope derived Claude session and prompt IDs.
// DeviceIDs follow the upstream pool rule where lowercase hexadecimal 64-character entries normalize to the first pool entry.
type ClaudeCloakCredentialInput struct {
	ID          string
	Index       string
	AccountUUID string
	DeviceIDs   []string
	FileName    string
	APIKey      string
}

// ClaudeCloakCredentialScope returns a stable non-secret scope for the selected credential, or empty when none exists.
// Priority follows id, index, account UUID, first valid device ID, credential file name, then a truncated SHA-256 key digest.
func ClaudeCloakCredentialScope(in ClaudeCloakCredentialInput) string {
	if id := strings.TrimSpace(in.ID); id != "" {
		return "id:" + id
	}
	if index := strings.TrimSpace(in.Index); index != "" {
		return "index:" + index
	}
	if account := strings.TrimSpace(in.AccountUUID); account != "" {
		return "account:" + account
	}
	for _, raw := range in.DeviceIDs {
		if deviceID, ok := claudeCloakNormalizeDeviceID(raw); ok {
			return "device:" + deviceID
		}
	}
	if fileName := strings.TrimSpace(in.FileName); fileName != "" {
		return "file:" + fileName
	}
	if apiKey := strings.TrimSpace(in.APIKey); apiKey != "" {
		sum := sha256.Sum256([]byte(apiKey))
		return "key:" + hex.EncodeToString(sum[:16])
	}
	return ""
}

// DeriveClaudeCloakSessionUUID resolves the outbound Claude session ID for the selected credential and request.
// Confirmed callers preserve a native UUID session verbatim (or derive a deterministic UUIDv4 for non-UUID identity).
// Unconfirmed callers drop X-Claude-Code-Session-Id and metadata.user_id before extracting session identity, anchor
// message-hash fallback on the turn-1 root (system and first user text), and scope by credential when a scope exists.
// When no session identity or first user text exists, a fresh random UUIDv4 is returned, matching upstream fallback.
func DeriveClaudeCloakSessionUUID(in ClaudeCloakCredentialInput, headers http.Header, originalPayload, translatedPayload []byte, confirmedClaudeCode bool) string {
	if confirmedClaudeCode {
		return claudeCloakNativeSessionUUID(claudeCloakSessionIdentity(headers, originalPayload, translatedPayload))
	}
	cleanHeaders, cleanOriginal, cleanTranslated := claudeCloakStripUnconfirmedSessionSignals(headers, originalPayload, translatedPayload)
	identity := claudeCloakSessionIdentity(cleanHeaders, cleanOriginal, cleanTranslated)
	if identity == "" {
		return GenerateRandomUUID()
	}
	return claudeCloakScopedSessionUUID(ClaudeCloakCredentialScope(in), identity)
}

func claudeCloakScopedSessionUUID(credScope, identity string) string {
	if credScope != "" {
		return claudeCloakDeterministicUUIDv4(claudeCloakSessionSeedDomain + "cred\x00" + credScope + "\x00" + identity)
	}
	return claudeCloakDeterministicUUIDv4(claudeCloakSessionSeedDomain + identity)
}

func claudeCloakDeterministicUUIDv4(seed string) string {
	digest := sha256.Sum256([]byte(seed))
	digest[6] = (digest[6] & 0x0f) | 0x40
	digest[8] = (digest[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", digest[0:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
}

func claudeCloakNormalizeDeviceID(raw string) (string, bool) {
	deviceID := strings.ToLower(strings.TrimSpace(raw))
	if len(deviceID) != 64 {
		return "", false
	}
	for _, c := range []byte(deviceID) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return deviceID, true
}

func claudeCloakNativeSessionUUID(identity string) string {
	if identity == "" {
		return GenerateRandomUUID()
	}
	if rest, ok := strings.CutPrefix(identity, "claude:"); ok {
		if parsed, err := uuid.Parse(rest); err == nil {
			return parsed.String()
		}
	}
	if parsed, err := uuid.Parse(identity); err == nil {
		return parsed.String()
	}
	return claudeCloakDeterministicUUIDv4(claudeCloakSessionSeedDomain + identity)
}

func claudeCloakStripUnconfirmedSessionSignals(headers http.Header, originalPayload, translatedPayload []byte) (http.Header, []byte, []byte) {
	var cleanHeaders http.Header
	if headers != nil {
		cleanHeaders = make(http.Header, len(headers))
		for key, values := range headers {
			if strings.EqualFold(key, "X-Claude-Code-Session-Id") {
				continue
			}
			copied := make([]string, len(values))
			copy(copied, values)
			cleanHeaders[key] = copied
		}
	}
	return cleanHeaders, claudeCloakDeleteMetadataUserID(originalPayload), claudeCloakDeleteMetadataUserID(translatedPayload)
}

func claudeCloakDeleteMetadataUserID(payload []byte) []byte {
	if len(payload) == 0 || !gjson.GetBytes(payload, "metadata.user_id").Exists() {
		return payload
	}
	updated, err := sjson.DeleteBytes(payload, "metadata.user_id")
	if err != nil {
		return payload
	}
	return updated
}

func claudeCloakSessionIdentity(headers http.Header, originalPayload, translatedPayload []byte) string {
	if explicit := claudeCloakExplicitSessionSignal(headers, originalPayload); explicit != "" {
		return explicit
	}
	if len(translatedPayload) > 0 {
		if explicit := claudeCloakExplicitSessionSignal(headers, translatedPayload); explicit != "" {
			return explicit
		}
	}
	for _, payload := range [][]byte{originalPayload, translatedPayload} {
		primary, fallback := claudeCloakMessageHashIDs(payload)
		if primary == "" {
			continue
		}
		if strings.HasPrefix(primary, claudeCloakMessageHashPrefix) && strings.HasPrefix(fallback, claudeCloakMessageHashPrefix) {
			return fallback
		}
		return primary
	}
	return ""
}

func claudeCloakExplicitSessionSignal(headers http.Header, body []byte) string {
	if value := claudeCloakSessionHeaderValue(headers, "X-Claude-Code-Session-Id"); value != "" {
		return value
	}
	if len(body) > 0 && gjson.ValidBytes(body) {
		uid := gjson.GetBytes(body, "metadata.user_id")
		if uid.Type == gjson.String {
			if parsed := wire.ParseMetadataUserID(uid.String()); parsed != nil {
				if id := claudeCloakCleanSessionCandidate(parsed.SessionID); id != "" {
					return id
				}
			}
		}
	}
	for _, name := range []string{"Session-Id", "X-Session-ID", "X-Session-Affinity", "X-Client-Request-Id"} {
		if value := claudeCloakSessionHeaderValue(headers, name); value != "" {
			return value
		}
	}
	if len(body) > 0 && gjson.ValidBytes(body) {
		for _, path := range []string{
			"metadata.session_id", "session_id", "sessionId",
			"prompt_cache_key", "conversation.id", "conversation", "conversation_id", "metadata.user_id",
		} {
			field := gjson.GetBytes(body, path)
			if field.Type != gjson.String {
				continue
			}
			if id := claudeCloakCleanSessionCandidate(field.String()); id != "" {
				return id
			}
		}
	}
	return ""
}

func claudeCloakSessionHeaderValue(headers http.Header, name string) string {
	keys := make([]string, 0, len(headers))
	for key := range headers {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	slices.Sort(keys)
	for _, key := range keys {
		for _, value := range headers[key] {
			if id := claudeCloakCleanSessionCandidate(value); id != "" {
				return id
			}
		}
	}
	return ""
}

func claudeCloakCleanSessionCandidate(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > claudeCloakMaxSessionLength {
		return ""
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	return value
}

func claudeCloakMessageHashIDs(payload []byte) (string, string) {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return "", ""
	}
	var systemPrompt, firstUserMsg, firstAssistantMsg string
	if messages := gjson.GetBytes(payload, "messages"); messages.IsArray() {
		messages.ForEach(func(_, msg gjson.Result) bool {
			content := claudeCloakMessageContentText(msg.Get("content"))
			if content == "" {
				return true
			}
			switch msg.Get("role").String() {
			case "system":
				if systemPrompt == "" {
					systemPrompt = claudeCloakTruncateString(content, claudeCloakSessionHashMaxBytes)
				}
			case "user":
				if firstUserMsg == "" {
					firstUserMsg = claudeCloakTruncateString(content, claudeCloakSessionHashMaxBytes)
				}
			case "assistant":
				if firstAssistantMsg == "" {
					firstAssistantMsg = claudeCloakTruncateString(content, claudeCloakSessionHashMaxBytes)
				}
			}
			return systemPrompt == "" || firstUserMsg == "" || firstAssistantMsg == ""
		})
	}
	if systemPrompt == "" {
		systemPrompt = claudeCloakTruncateString(claudeCloakTopSystemText(payload), claudeCloakSessionHashMaxBytes)
	}
	if firstUserMsg == "" {
		return "", ""
	}
	shortHash := claudeCloakMessageHash(systemPrompt, firstUserMsg, "")
	if firstAssistantMsg == "" {
		return shortHash, ""
	}
	return claudeCloakMessageHash(systemPrompt, firstUserMsg, firstAssistantMsg), shortHash
}

func claudeCloakMessageContentText(content gjson.Result) string {
	if content.Type == gjson.String {
		return content.String()
	}
	if !content.IsArray() {
		return ""
	}
	var texts []string
	content.ForEach(func(_, part gjson.Result) bool {
		if part.Get("type").String() == "text" {
			if text := part.Get("text").String(); text != "" {
				texts = append(texts, text)
			}
		}
		return true
	})
	return strings.Join(texts, " ")
}

func claudeCloakTopSystemText(payload []byte) string {
	system := gjson.GetBytes(payload, "system")
	if system.Type == gjson.String {
		return system.String()
	}
	if !system.IsArray() {
		return ""
	}
	text := ""
	system.ForEach(func(_, part gjson.Result) bool {
		if candidate := part.Get("text").String(); candidate != "" {
			text = candidate
			return false
		}
		return true
	})
	return text
}

func claudeCloakMessageHash(systemPrompt, userMsg, assistantMsg string) string {
	h := fnv.New64a()
	if systemPrompt != "" {
		_, _ = h.Write([]byte("sys:" + systemPrompt + "\n"))
	}
	if userMsg != "" {
		_, _ = h.Write([]byte("usr:" + userMsg + "\n"))
	}
	if assistantMsg != "" {
		_, _ = h.Write([]byte("ast:" + assistantMsg + "\n"))
	}
	return fmt.Sprintf("msg:%016x", h.Sum64())
}

func claudeCloakTruncateString(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}
