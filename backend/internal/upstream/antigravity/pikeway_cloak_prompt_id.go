package antigravity

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// pikeway_cloak_prompt_id.go implements the pure cross-account prompt_id remapping
// logic from refused commit 9194754d2f. On cross-account failover the official
// client's prompt_id is deterministically remapped per target credential in a
// separate namespace from cascade IDs, stale copies in top-level labels and
// X-Aicode-Prompt-Id label/header slots are cleared, and remaps stay stable for
// follow-up turns and read-only keepalives without global SessionCache or LRU
// ownership state.

const (
	// AICodePromptIDHeader is the HTTP correlation header carrying prompt_id for
	// Business AICode requests.
	AICodePromptIDHeader = "X-Aicode-Prompt-Id"

	antigravityPromptIDNamespace = 1 // kind=1 matches upstream antigravityAgentIDPrompt
)

// RemapAntigravityPromptIDForCredential deterministically derives an RFC 4122
// version-5 UUID scoped to credentialID from rawPromptID (trimmed, with ':' mapped
// to '-'), avoiding rawPromptID itself and every non-empty value in avoid (such as
// cascade, root, parent, and trajectory IDs). The same (credentialID, rawPromptID,
// avoid) inputs always yield the same UUID with no shared mutable state, keeping
// follow-up turns correlated and keepalives read-only. Blank rawPromptID returns "".
func RemapAntigravityPromptIDForCredential(credentialID, rawPromptID string, avoid ...string) string {
	raw := strings.ReplaceAll(strings.TrimSpace(rawPromptID), ":", "-")
	if raw == "" {
		return ""
	}
	owner := strings.TrimSpace(credentialID)
	avoidSet := make(map[string]struct{}, len(avoid))
	for _, bad := range avoid {
		if bad != "" {
			avoidSet[bad] = struct{}{}
		}
	}
	for salt := 0; ; salt++ {
		candidate := deriveAntigravityPromptUUID(owner, raw, salt)
		if candidate == raw {
			continue
		}
		if _, conflict := avoidSet[candidate]; !conflict {
			return candidate
		}
	}
}

// ApplyAntigravityPromptIDFailover returns body with prompt_id rewritten for a
// cross-account failover to credentialID when crossAccount is true. The incoming
// prompt ID is read from request.labels.prompt_id, falling back to top-level
// labels.prompt_id. Top-level labels.prompt_id and both
// labels.X-Aicode-Prompt-Id and request.labels.X-Aicode-Prompt-Id stale copies are
// always removed on cross-account failover; a missing prompt_id is never
// fabricated. When crossAccount is false, body is returned unchanged so same-
// account retries and A->B->A returns to Account A keep their native prompt_id.
func ApplyAntigravityPromptIDFailover(body []byte, credentialID string, crossAccount bool) ([]byte, error) {
	if !crossAccount {
		return body, nil
	}
	if !gjson.ValidBytes(body) {
		return nil, errors.New("antigravity failover prompt_id: invalid JSON body")
	}

	rawIncoming := gjsonStringField(gjson.GetBytes(body, "request.labels.prompt_id"))
	if strings.TrimSpace(rawIncoming) == "" {
		rawIncoming = gjsonStringField(gjson.GetBytes(body, "labels.prompt_id"))
	}
	incoming := strings.ReplaceAll(strings.TrimSpace(rawIncoming), ":", "-")

	avoid := make([]string, 0, 4)
	for _, key := range []string{"cascade_id", "root_cascade_id", "parent_cascade_id", "trajectory_id"} {
		if v := gjsonStringField(gjson.GetBytes(body, "request.labels."+key)); v != "" {
			avoid = append(avoid, strings.ReplaceAll(v, ":", "-"))
		}
	}

	out := body
	var err error
	if incoming != "" {
		mapped := RemapAntigravityPromptIDForCredential(credentialID, incoming, avoid...)
		if out, err = sjson.SetBytes(out, "request.labels.prompt_id", mapped); err != nil {
			return nil, err
		}
	}
	for _, path := range []string{"labels.prompt_id", "request.labels." + AICodePromptIDHeader, "labels." + AICodePromptIDHeader} {
		if out, err = sjson.DeleteBytes(out, path); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SyncAntigravityPromptIDHeader writes request.labels.prompt_id from body into
// headers[AICodePromptIDHeader], overwriting any stale header copied from an
// earlier account, or deletes the header when prompt_id is missing, non-string, or
// unsafe for an HTTP header value. A nil headers map is a no-op.
func SyncAntigravityPromptIDHeader(headers http.Header, body []byte) {
	if headers == nil {
		return
	}
	val := strings.TrimSpace(gjsonStringField(gjson.GetBytes(body, "request.labels.prompt_id")))
	if val == "" || strings.ContainsAny(val, "\r\n") {
		headers.Del(AICodePromptIDHeader)
		return
	}
	headers.Set(AICodePromptIDHeader, val)
}

func deriveAntigravityPromptUUID(owner, rawID string, salt int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "antigravity-remap\x00%d\x00%s\x00%s\x00%s\x00%d\x00%s\x00%d",
		antigravityPromptIDNamespace, owner, "", "", 0, rawID, salt))
	var u uuid.UUID
	copy(u[:], sum[:16])
	u[6] = (u[6] & 0x0f) | 0x50
	u[8] = (u[8] & 0x3f) | 0x80
	return u.String()
}

func gjsonStringField(res gjson.Result) string {
	if res.Type != gjson.String {
		return ""
	}
	return res.String()
}
