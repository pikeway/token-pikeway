package anthropic

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

var pikewayClaudeCloakLegacySessionRe = regexp.MustCompile(`_session_([a-f0-9-]+)$`)

// pikeway_cloak_date_key.go derives credential-independent, local-only session
// keys for session date pinning. It ports CLIProxyAPI commits d535b7610b
// (caller-scoped session UUID for unconfirmed callers) and 9a48d95499
// (x-opencode-session-id child isolation). Derived keys are never sent upstream
// and inputs (headers and payloads) are never mutated.

// ClaudeCloakDatePinKeyInput carries the request signals used to derive a local
// session date-pin key. CallerScope is an opaque namespace string for the
// downstream caller (derive it from the downstream API key with
// ClaudeCloakDatePinCallerScope). ExecutionSessionID is optional explicit
// execution session metadata.
type ClaudeCloakDatePinKeyInput struct {
	Headers             http.Header
	OriginalPayload     []byte
	TranslatedPayload   []byte
	ConfirmedClaudeCode bool
	CallerScope         string
	ExecutionSessionID  string
}

// ClaudeCloakDatePinCallerScope returns an irreversible SHA-256 namespace for a
// downstream API key, matching CPA session.CallerScope. Blank input returns "".
func ClaudeCloakDatePinCallerScope(apiKey string) string {
	value := strings.TrimSpace(apiKey)
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("cli-proxy-api:caller-scope:v1\x00" + value))
	return hex.EncodeToString(sum[:])
}

// ClaudeCloakDatePinSessionKey returns the local session date-pin key used to
// index a ClaudeCloakDatePinStore. It never mutates headers or payload bytes and
// never changes routing affinity or outbound session UUIDs:
//   - Confirmed native Claude Code keeps its bare native session UUID (or hashed
//     claude: identity for subagent-scoped identities).
//   - Non-confirmed OpenCode requests carrying a distinct valid
//     x-opencode-session-id alongside X-Session-Id or X-Session-Affinity key on
//     the child ID with the matching header/affinity prefix, so resuming the
//     child directly yields the same key while the parent keeps its legacy key.
//   - Non-confirmed callers without a stronger explicit non-Claude session
//     identity (i.e. identity empty or msg:/derived:/clientreq:) that supply a
//     valid Claude session UUID in X-Claude-Code-Session-Id or metadata.user_id
//     key on SHA1UUID(NameSpaceOID, callerScope + canonical UUID [+ agent ID]).
//   - Other explicit session identities use SHA1UUID(NameSpaceOID, identity),
//     and an empty identity returns "".
func ClaudeCloakDatePinSessionKey(in ClaudeCloakDatePinKeyInput) string {
	rawHeaders := in.Headers
	rawOrig := in.OriginalPayload
	rawTrans := in.TranslatedPayload
	headers, orig, trans := rawHeaders, rawOrig, rawTrans
	if !in.ConfirmedClaudeCode {
		headers = pikewayClaudeCloakStripClaudeSessionHeaders(headers)
		orig = pikewayClaudeCloakDeleteUserID(orig)
		trans = pikewayClaudeCloakDeleteUserID(trans)
	}

	identity := pikewayClaudeCloakDatePinIdentity(headers, orig, trans, in.ConfirmedClaudeCode, in.ExecutionSessionID)
	if !in.ConfirmedClaudeCode && !pikewayClaudeCloakStrongPinIdentity(identity) {
		if claudeUUID, agentID := pikewayClaudeCloakUnconfirmedSessionUUID(rawHeaders, rawOrig, rawTrans); claudeUUID != "" {
			stableInput := "cli-proxy-api\x00claude\x00date-pin\x00unconfirmed-session\x00" + in.CallerScope + "\x00" + claudeUUID
			if agentID != "" {
				stableInput += "\x00agent\x00" + agentID
			}
			return uuid.NewSHA1(uuid.NameSpaceOID, []byte(stableInput)).String()
		}
	}
	if identity == "" {
		return ""
	}
	if raw, ok := strings.CutPrefix(identity, "claude:"); ok {
		if parsed, err := uuid.Parse(raw); err == nil {
			return parsed.String()
		}
	}
	if parsed, err := uuid.Parse(identity); err == nil {
		return parsed.String()
	}
	stableInput := "cli-proxy-api\x00claude\x00agent-conversation\x00" + identity
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(stableInput)).String()
}

func pikewayClaudeCloakStrongPinIdentity(identity string) bool {
	if identity == "" {
		return false
	}
	return !strings.HasPrefix(identity, "msg:") &&
		!strings.HasPrefix(identity, "derived:") &&
		!strings.HasPrefix(identity, "clientreq:")
}

func pikewayClaudeCloakDatePinIdentity(headers http.Header, orig, trans []byte, confirmed bool, executionSessionID string) string {
	if !confirmed {
		if openCodeSID := pikewayClaudeCloakSessionHeaderValue(headers, "X-Opencode-Session-Id"); openCodeSID != "" {
			xSessionID := pikewayClaudeCloakSessionHeaderValue(headers, "X-Session-ID")
			xSessionAffinity := ""
			if xSessionID == "" {
				xSessionAffinity = pikewayClaudeCloakSessionHeaderValue(headers, "X-Session-Affinity")
			}
			if openCodeSID != xSessionID && (xSessionID != "" || openCodeSID != xSessionAffinity) {
				if xSessionID == "" && xSessionAffinity != "" {
					return pikewayClaudeCloakBoundIdentity("affinity:" + pikewayClaudeCloakEncodeSegment(openCodeSID))
				}
				return pikewayClaudeCloakBoundIdentity("header:" + pikewayClaudeCloakEncodeSegment(openCodeSID))
			}
		}
	}
	if id := pikewayClaudeCloakLegacySessionIdentity(headers, orig, executionSessionID); id != "" {
		return id
	}
	if len(trans) > 0 && !bytes.Equal(trans, orig) {
		return pikewayClaudeCloakLegacySessionIdentity(headers, trans, executionSessionID)
	}
	return ""
}

func pikewayClaudeCloakStripClaudeSessionHeaders(headers http.Header) http.Header {
	out := headers.Clone()
	if out == nil {
		return make(http.Header)
	}
	for key := range out {
		if strings.EqualFold(key, "X-Claude-Code-Session-Id") {
			delete(out, key)
		}
	}
	return out
}

func pikewayClaudeCloakDeleteUserID(payload []byte) []byte {
	if len(payload) == 0 || !gjson.GetBytes(payload, "metadata.user_id").Exists() {
		return payload
	}
	updated, err := sjson.DeleteBytes(payload, "metadata.user_id")
	if err != nil {
		return payload
	}
	return updated
}

func pikewayClaudeCloakNormalizeExplicitID(raw string) string {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return ""
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 256 {
		return ""
	}
	return strings.Clone(trimmed)
}

func pikewayClaudeCloakSessionHeaderValue(headers http.Header, name string) string {
	if headers == nil {
		return ""
	}
	canonical := http.CanonicalHeaderKey(name)
	for _, value := range headers[canonical] {
		if normalized := pikewayClaudeCloakNormalizeExplicitID(value); normalized != "" {
			return normalized
		}
	}
	var fallbackKeys []string
	for key := range headers {
		if key != canonical && strings.EqualFold(key, name) {
			fallbackKeys = append(fallbackKeys, key)
		}
	}
	sort.Strings(fallbackKeys)
	for _, key := range fallbackKeys {
		for _, value := range headers[key] {
			if normalized := pikewayClaudeCloakNormalizeExplicitID(value); normalized != "" {
				return normalized
			}
		}
	}
	return ""
}

func pikewayClaudeCloakField(obj gjson.Result, key string) gjson.Result {
	return pikewayClaudeCloakFirstField(obj, key)
}

func pikewayClaudeCloakFieldExists(obj gjson.Result, key string) bool {
	return pikewayClaudeCloakFirstField(obj, key).Exists()
}

func pikewayClaudeCloakFirstField(obj gjson.Result, target string) gjson.Result {
	if !obj.IsObject() {
		return gjson.Result{}
	}
	var found gjson.Result
	obj.ForEach(func(k, v gjson.Result) bool {
		if k.String() == target {
			found = v
			return false
		}
		return true
	})
	return found
}

func pikewayClaudeCloakFirstString(obj gjson.Result, key string) string {
	return pikewayClaudeCloakFirstField(obj, key).String()
}

func pikewayClaudeCloakFirstPath(root gjson.Result, path ...string) string {
	cur := root
	for _, seg := range path {
		cur = pikewayClaudeCloakFirstField(cur, seg)
		if !cur.Exists() {
			return ""
		}
	}
	return cur.String()
}

func pikewayClaudeCloakEncodeSegment(raw string) string {
	if !strings.Contains(raw, ":agent") {
		return raw
	}
	return strings.ReplaceAll(strings.ReplaceAll(raw, ":agent~", ":agent~~"), ":agent:", ":agent~;")
}

func pikewayClaudeCloakBoundIdentity(id string) string {
	if len(id) <= 256 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	hashHex := hex.EncodeToString(sum[:])
	prefixLen := 255 - 1 - len(hashHex)
	prefixLen = min(prefixLen, len(id))
	prefix := id[:prefixLen]
	for !utf8.ValidString(prefix) && prefix != "" {
		prefix = prefix[:len(prefix)-1]
	}
	return prefix + "#" + hashHex
}

func pikewayClaudeCloakNormalizeDatePinAgentID(raw string) string {
	agentID := pikewayClaudeCloakNormalizeExplicitID(raw)
	if agentID == "" || agentID == "main" {
		return ""
	}
	return agentID
}

// pikewayClaudeCloakMetadataIdentities ports session.ClaudeMetadataIdentities:
// reads metadata.user_id (or request.metadata.user_id when top-level user_id is
// empty and no contents key exists), parsing JSON session_id/agent_id or legacy
// _session_<id> suffix and metadata agent fields.
func pikewayClaudeCloakMetadataIdentities(payload []byte) (sessionID, parentSessionID, agentID string) {
	if len(payload) == 0 {
		return "", "", ""
	}
	root := wirejson.ParseView(payload)
	if !root.IsObject() {
		return "", "", ""
	}
	metaObj := pikewayClaudeCloakFirstField(root, "metadata")
	reqObj := pikewayClaudeCloakFirstField(root, "request")
	contentsVal := pikewayClaudeCloakFirstField(root, "contents")
	userID := strings.TrimSpace(pikewayClaudeCloakFirstString(metaObj, "user_id"))
	if userID == "" && reqObj.IsObject() && !contentsVal.Exists() {
		userID = strings.TrimSpace(pikewayClaudeCloakFirstString(pikewayClaudeCloakFirstField(reqObj, "metadata"), "user_id"))
	}
	if userID == "" {
		return "", "", ""
	}
	if strings.HasPrefix(userID, "{") {
		parsed := gjson.Parse(userID)
		sessionID = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(parsed, "session_id"))
		parentSessionID = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(parsed, "parent_session_id"))
		if parentSessionID == "" {
			parentSessionID = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(parsed, "parent_agent_id"))
		}
		if parentSessionID == "" {
			parentSessionID = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(parsed, "parent_id"))
		}
		agentID = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(parsed, "agent_id"))
		if agentID == "" {
			agentID = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(parsed, "subagent_id"))
		}
		return sessionID, parentSessionID, agentID
	}
	if matches := pikewayClaudeCloakLegacySessionRe.FindStringSubmatch(userID); len(matches) >= 2 {
		sid := pikewayClaudeCloakNormalizeExplicitID(matches[1])
		pAgent := pikewayClaudeCloakMetaParentAgent(metaObj)
		ag := pikewayClaudeCloakFirstNonEmptyMetaAgent(metaObj)
		return sid, pAgent, ag
	}
	return "", "", ""
}

func pikewayClaudeCloakMetaParentAgent(metaObj gjson.Result) string {
	for _, key := range []string{"parent_agent_id", "parent_session_id", "parent_id"} {
		if v := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(metaObj, key)); v != "" {
			return v
		}
	}
	return ""
}

func pikewayClaudeCloakFirstNonEmptyMetaAgent(metaObj gjson.Result) string {
	for _, key := range []string{"agent_id", "subagent_id"} {
		if v := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(metaObj, key)); v != "" {
			return v
		}
	}
	return ""
}

func pikewayClaudeCloakMetadataAgentID(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	root := wirejson.ParseView(payload)
	if !root.IsObject() {
		return ""
	}
	if agentID := pikewayClaudeCloakFirstNonEmptyMetaAgent(pikewayClaudeCloakField(root, "metadata")); agentID != "" {
		return agentID
	}
	if !pikewayClaudeCloakFieldExists(root, "contents") {
		if reqRoot := pikewayClaudeCloakField(root, "request"); reqRoot.IsObject() {
			if agentID := pikewayClaudeCloakFirstNonEmptyMetaAgent(pikewayClaudeCloakField(reqRoot, "metadata")); agentID != "" {
				return agentID
			}
		}
	}
	return ""
}

func pikewayClaudeCloakFirstNonEmptyMetadataAgentID(orig, trans []byte) string {
	if agentID := pikewayClaudeCloakMetadataAgentID(orig); agentID != "" {
		return agentID
	}
	if len(trans) > 0 && !bytes.Equal(orig, trans) {
		return pikewayClaudeCloakMetadataAgentID(trans)
	}
	return ""
}

func pikewayClaudeCloakUnconfirmedSessionUUID(headers http.Header, orig, trans []byte) (string, string) {
	headerAgentID := pikewayClaudeCloakSessionHeaderValue(headers, "X-Claude-Code-Agent-Id")
	if rawHeader := pikewayClaudeCloakSessionHeaderValue(headers, "X-Claude-Code-Session-Id"); rawHeader != "" {
		if parsed, err := uuid.Parse(rawHeader); err == nil {
			agentID := headerAgentID
			if agentID == "" {
				agentID = pikewayClaudeCloakFirstNonEmptyMetadataAgentID(orig, trans)
			}
			if agentID == "" {
				_, _, metaAgent := pikewayClaudeCloakMetadataIdentities(orig)
				agentID = metaAgent
				if agentID == "" && len(trans) > 0 && !bytes.Equal(orig, trans) {
					_, _, agentID = pikewayClaudeCloakMetadataIdentities(trans)
				}
			}
			return parsed.String(), pikewayClaudeCloakNormalizeDatePinAgentID(agentID)
		}
	}
	for _, payload := range [][]byte{orig, trans} {
		if len(payload) == 0 {
			continue
		}
		metaSID, _, metaAgentID := pikewayClaudeCloakMetadataIdentities(payload)
		if metaSID == "" {
			continue
		}
		if parsed, err := uuid.Parse(metaSID); err == nil {
			agentID := metaAgentID
			if agentID == "" {
				agentID = headerAgentID
			}
			if agentID == "" {
				agentID = pikewayClaudeCloakMetadataAgentID(payload)
			}
			if agentID == "" {
				agentID = pikewayClaudeCloakFirstNonEmptyMetadataAgentID(orig, trans)
			}
			return parsed.String(), pikewayClaudeCloakNormalizeDatePinAgentID(agentID)
		}
	}
	return "", ""
}

func pikewayClaudeCloakBodySessionCandidate(root gjson.Result, reqRoot gjson.Result, hasNested bool, paths ...string) string {
	for _, path := range paths {
		segs := strings.Split(path, ".")
		if v := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstPath(root, segs...)); v != "" {
			return v
		}
		if hasNested {
			if v := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstPath(reqRoot, segs...)); v != "" {
				return v
			}
		}
	}
	return ""
}

func pikewayClaudeCloakExtractSubagentID(headers http.Header, root, reqRoot gjson.Result, hasNested bool) string {
	if root.Exists() {
		for _, path := range [][]string{{"metadata", "agent_id"}, {"metadata", "subagent_id"}} {
			if agentID := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstPath(root, path...)); agentID != "" && agentID != "main" {
				return agentID
			}
		}
	}
	for _, name := range []string{"X-Claude-Code-Agent-Id", "X-Agent-Id"} {
		if agentID := pikewayClaudeCloakSessionHeaderValue(headers, name); agentID != "" && agentID != "main" {
			return agentID
		}
	}
	if hasNested {
		for _, path := range [][]string{{"metadata", "agent_id"}, {"metadata", "subagent_id"}} {
			if agentID := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstPath(reqRoot, path...)); agentID != "" && agentID != "main" {
				return agentID
			}
		}
	}
	return ""
}

func pikewayClaudeCloakHeaderSessionID(headers http.Header, root, reqRoot gjson.Result, hasNested bool, prefix, sid string) string {
	encodedSID := pikewayClaudeCloakEncodeSegment(sid)
	agentID := pikewayClaudeCloakExtractSubagentID(headers, root, reqRoot, hasNested)
	if agentID != "" {
		return pikewayClaudeCloakBoundIdentity(prefix + encodedSID + ":agent:" + pikewayClaudeCloakEncodeSegment(agentID))
	}
	return pikewayClaudeCloakBoundIdentity(prefix + encodedSID)
}

// pikewayClaudeCloakLegacySessionIdentity ports ExtractSessionID primary ID
// priority for Claude Messages and common harness headers/body fields.
func pikewayClaudeCloakLegacySessionIdentity(headers http.Header, payload []byte, executionSessionID string) string {
	var root, reqRoot gjson.Result
	hasNested := false
	if len(payload) > 0 {
		root = wirejson.ParseView(payload)
		req := pikewayClaudeCloakField(root, "request")
		hasNested = req.Exists() && !pikewayClaudeCloakFieldExists(root, "contents")
		if hasNested {
			reqRoot = req
		}
	}
	metaSID, _, metaAgentID := pikewayClaudeCloakMetadataIdentities(payload)

	if sid := pikewayClaudeCloakSessionHeaderValue(headers, "X-Claude-Code-Session-Id"); sid != "" {
		agentID := pikewayClaudeCloakSessionHeaderValue(headers, "X-Claude-Code-Agent-Id")
		if agentID == "" && root.Exists() {
			agentID = pikewayClaudeCloakFirstNonEmptyMetaAgent(pikewayClaudeCloakField(root, "metadata"))
			if agentID == "" && hasNested {
				agentID = pikewayClaudeCloakFirstNonEmptyMetaAgent(pikewayClaudeCloakField(reqRoot, "metadata"))
			}
		}
		if agentID == "" {
			agentID = metaAgentID
		}
		if agentID != "" && agentID != "main" {
			return pikewayClaudeCloakBoundIdentity("claude:" + sid + ":agent:" + agentID)
		}
		return pikewayClaudeCloakBoundIdentity("claude:" + sid)
	}

	if metaSID != "" {
		agentID := metaAgentID
		if agentID == "" {
			agentID = pikewayClaudeCloakSessionHeaderValue(headers, "X-Claude-Code-Agent-Id")
		}
		if agentID == "" && root.Exists() {
			agentID = pikewayClaudeCloakFirstNonEmptyMetaAgent(pikewayClaudeCloakField(root, "metadata"))
			if agentID == "" && hasNested {
				agentID = pikewayClaudeCloakFirstNonEmptyMetaAgent(pikewayClaudeCloakField(reqRoot, "metadata"))
			}
		}
		if agentID != "" && agentID != "main" {
			return pikewayClaudeCloakBoundIdentity("claude:" + metaSID + ":agent:" + agentID)
		}
		return pikewayClaudeCloakBoundIdentity("claude:" + metaSID)
	}

	sid := pikewayClaudeCloakSessionHeaderValue(headers, "Session-Id")
	if sid == "" {
		sid = pikewayClaudeCloakSessionHeaderValue(headers, "Session_id")
	}
	tid := pikewayClaudeCloakSessionHeaderValue(headers, "Thread-Id")
	if tid == "" {
		tid = pikewayClaudeCloakSessionHeaderValue(headers, "Thread_id")
	}
	if turnMeta := pikewayClaudeCloakSessionHeaderValue(headers, "X-Codex-Turn-Metadata"); turnMeta != "" && gjson.Valid(turnMeta) {
		tm := gjson.Parse(turnMeta)
		if sid == "" {
			sid = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(tm, "session_id"))
		}
		if tid == "" {
			tid = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(tm, "thread_id"))
		}
	}
	if sid != "" || tid != "" {
		sessionID := sid
		if sessionID == "" {
			sessionID = tid
		}
		return pikewayClaudeCloakBoundIdentity("codex:" + sessionID)
	}

	if agySID := pikewayClaudeCloakSessionHeaderValue(headers, "X-Http-Session-Id"); agySID != "" {
		return pikewayClaudeCloakHeaderSessionID(headers, root, reqRoot, hasNested, "agy:", agySID)
	}
	for _, spec := range []struct {
		header string
		prefix string
	}{
		{"X-Session-ID", "header:"},
		{"X-Session-Affinity", "affinity:"},
		{"X-Slot-Session-Id", "slot:"},
		{"X-Conversation-Id", "conv:"},
		{"X-Thread-Id", "thread:"},
		{"X-Client-Request-Id", "clientreq:"},
	} {
		if val := pikewayClaudeCloakSessionHeaderValue(headers, spec.header); val != "" {
			return pikewayClaudeCloakHeaderSessionID(headers, root, reqRoot, hasNested, spec.prefix, val)
		}
	}
	for _, taskHeader := range []string{"X-Task-ID", "X-Task_ID"} {
		if val := pikewayClaudeCloakSessionHeaderValue(headers, taskHeader); val != "" {
			return pikewayClaudeCloakHeaderSessionID(headers, root, reqRoot, hasNested, "task:", val)
		}
	}

	if len(payload) > 0 && root.Exists() {
		if v := pikewayClaudeCloakBodySessionCandidate(root, reqRoot, hasNested, "cachedContent", "cached_content"); v != "" {
			return pikewayClaudeCloakBoundIdentity("geminicache:" + v)
		}
		if v := pikewayClaudeCloakBodySessionCandidate(root, reqRoot, hasNested, "thread_id", "threadId", "metadata.thread_id"); v != "" {
			return pikewayClaudeCloakBoundIdentity("thread:" + pikewayClaudeCloakEncodeSegment(v))
		}
		agentID := pikewayClaudeCloakExtractSubagentID(headers, root, reqRoot, hasNested)
		for _, path := range []string{
			"labels.cascade_id", "session_id", "sessionId", "sessionID", "child_session_id", "childSessionId",
			"metadata.session_id", "metadata.sessionId", "metadata.sessionID", "metadata.child_session_id",
			"extra_body.session_id", "extra_body.sessionId", "extra_body.sessionID",
		} {
			segs := strings.Split(path, ".")
			sid := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstPath(root, segs...))
			if sid == "" && hasNested {
				sid = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstPath(reqRoot, segs...))
			}
			if sid != "" {
				encoded := pikewayClaudeCloakEncodeSegment(sid)
				if agentID != "" {
					return pikewayClaudeCloakBoundIdentity("session:" + encoded + ":agent:" + pikewayClaudeCloakEncodeSegment(agentID))
				}
				return pikewayClaudeCloakBoundIdentity("session:" + encoded)
			}
		}
		for _, path := range []string{
			"task_id", "taskId", "taskID", "action_id", "actionId", "actionID",
			"metadata.task_id", "metadata.taskId", "metadata.taskID", "metadata.action_id", "metadata.actionId",
			"extra_body.task_id", "extra_body.taskId", "extra_body.taskID",
		} {
			if v := pikewayClaudeCloakBodySessionCandidate(root, reqRoot, hasNested, path); v != "" {
				return pikewayClaudeCloakBoundIdentity("task:" + pikewayClaudeCloakEncodeSegment(v))
			}
		}
		pck := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(root, "prompt_cache_key"))
		if pck == "" {
			pck = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(root, "promptCacheKey"))
		}
		if pck != "" {
			return pikewayClaudeCloakBoundIdentity("pck:" + pck)
		}
		conv := pikewayClaudeCloakField(root, "conversation")
		if !conv.Exists() && hasNested {
			conv = pikewayClaudeCloakField(reqRoot, "conversation")
		}
		if convID := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(conv, "id")); convID != "" {
			return pikewayClaudeCloakBoundIdentity("conv:" + pikewayClaudeCloakEncodeSegment(convID))
		} else if conv.Type == gjson.String {
			if convID := pikewayClaudeCloakNormalizeExplicitID(conv.String()); convID != "" {
				return pikewayClaudeCloakBoundIdentity("conv:" + pikewayClaudeCloakEncodeSegment(convID))
			}
		}
		userID := pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(pikewayClaudeCloakField(root, "metadata"), "user_id"))
		if userID == "" && hasNested {
			userID = pikewayClaudeCloakNormalizeExplicitID(pikewayClaudeCloakFirstString(pikewayClaudeCloakField(reqRoot, "metadata"), "user_id"))
		}
		if userID != "" {
			return pikewayClaudeCloakBoundIdentity("user:" + userID)
		}
		for _, path := range []string{"labels.conversation_id", "conversation_id", "conversationId", "chat_id", "chatId", "metadata.conversation_id", "extra_body.conversation_id"} {
			if v := pikewayClaudeCloakBodySessionCandidate(root, reqRoot, hasNested, path); v != "" {
				return pikewayClaudeCloakBoundIdentity("conv:" + pikewayClaudeCloakEncodeSegment(v))
			}
		}
	}

	if execID := pikewayClaudeCloakNormalizeExplicitID(executionSessionID); execID != "" {
		return pikewayClaudeCloakBoundIdentity("execution:" + execID)
	}
	return pikewayClaudeCloakMessageHashIdentity(payload)
}

func pikewayClaudeCloakMessageContentText(content gjson.Result) string {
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

func pikewayClaudeCloakTruncate100(s string) string {
	if len(s) > 100 {
		return s[:100]
	}
	return s
}

func pikewayClaudeCloakMessageHashIdentity(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	root := wirejson.ParseView(payload)
	var systemPrompt, firstUserMsg, firstAssistantMsg string
	messages := pikewayClaudeCloakField(root, "messages")
	if messages.IsArray() {
		messages.ForEach(func(_, msg gjson.Result) bool {
			role := msg.Get("role").String()
			content := pikewayClaudeCloakMessageContentText(msg.Get("content"))
			if content == "" {
				return true
			}
			switch role {
			case "system":
				if systemPrompt == "" {
					systemPrompt = pikewayClaudeCloakTruncate100(content)
				}
			case "user":
				if firstUserMsg == "" {
					firstUserMsg = pikewayClaudeCloakTruncate100(content)
				}
			case "assistant":
				if firstAssistantMsg == "" {
					firstAssistantMsg = pikewayClaudeCloakTruncate100(content)
				}
			}
			return systemPrompt == "" || firstUserMsg == "" || firstAssistantMsg == ""
		})
	}
	if systemPrompt == "" {
		topSystem := pikewayClaudeCloakField(root, "system")
		if topSystem.IsArray() {
			topSystem.ForEach(func(_, part gjson.Result) bool {
				if text := part.Get("text").String(); text != "" {
					systemPrompt = pikewayClaudeCloakTruncate100(text)
					return false
				}
				return true
			})
		} else if topSystem.Type == gjson.String {
			systemPrompt = pikewayClaudeCloakTruncate100(topSystem.String())
		}
	}
	if firstUserMsg == "" {
		return ""
	}
	compute := func(assistant string) string {
		h := fnv.New64a()
		if systemPrompt != "" {
			_, _ = h.Write([]byte("sys:" + systemPrompt + "\n"))
		}
		_, _ = h.Write([]byte("usr:" + firstUserMsg + "\n"))
		if assistant != "" {
			_, _ = h.Write([]byte("ast:" + assistant + "\n"))
		}
		return fmt.Sprintf("msg:%016x", h.Sum64())
	}
	return compute(firstAssistantMsg)
}
