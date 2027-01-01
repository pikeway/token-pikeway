package anthropic

import (
	"bytes"
	"crypto/sha256"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func pikewayKeyHeaders(kv ...string) http.Header {
	h := make(http.Header)
	for i := 0; i+1 < len(kv); i += 2 {
		h[kv[i]] = append(h[kv[i]], kv[i+1])
	}
	return h
}

func TestClaudeCloakDatePinSessionKeyUnconfirmedCallerScopedUUID(t *testing.T) {
	t.Parallel()

	const (
		sess1 = "11111111-2222-4333-8444-555555555551"
		sess2 = "11111111-2222-4333-8444-555555555552"
	)
	turn1A := []byte(`{"model":"claude-opus-5-6","system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.354.abc; cc_entrypoint=t3-code; cch=11111;"}],"messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>shared preamble</system-reminder>"},{"type":"text","text":"marker 1"}]}]}`)
	turn2ToolOnly := []byte(`{"model":"claude-opus-5-6","system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.354.abc; cc_entrypoint=t3-code; cch=22222;"}],"messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>shared preamble</system-reminder>"},{"type":"text","text":"marker 1"}]},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}]}`)
	turn3WithText := []byte(`{"model":"claude-opus-5-6","system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.354.abc; cc_entrypoint=t3-code; cch=33333;"}],"messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>shared preamble</system-reminder>"},{"type":"text","text":"marker 1"}]},{"role":"assistant","content":[{"type":"text","text":"Reading file"},{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}]}`)

	keyFor := func(h http.Header, body []byte, scope string) string {
		return ClaudeCloakDatePinSessionKey(ClaudeCloakDatePinKeyInput{
			Headers: h, OriginalPayload: body, TranslatedPayload: body,
			CallerScope: scope,
		})
	}
	key1 := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), turn1A, "caller-a")
	if key1 == "" || key1 == sess1 {
		t.Fatalf("unconfirmed date-pin key = %q, want non-empty scoped key distinct from raw UUID %q", key1, sess1)
	}
	if key2 := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), turn2ToolOnly, "caller-a"); key2 != key1 {
		t.Fatalf("key drifted on tool-only turn: %q vs %q", key2, key1)
	}
	if key3 := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), turn3WithText, "caller-a"); key3 != key1 {
		t.Fatalf("key drifted after first assistant text reply / cch change: %q vs %q", key3, key1)
	}
	if upper := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", strings.ToUpper(sess1)), turn1A, "caller-a"); upper != key1 {
		t.Fatalf("UUID case changed key: %q vs %q", upper, key1)
	}
	if sess2Key := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess2), turn1A, "caller-a"); sess2Key == "" || sess2Key == key1 {
		t.Fatalf("distinct session UUID collided: %q", sess2Key)
	}
	if callerB := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), turn1A, "caller-b"); callerB == key1 {
		t.Fatalf("different caller scopes collided on same UUID: %q", callerB)
	}

	// CallerScope from ClaudeCloakDatePinCallerScope matches direct scope input parity.
	scopeA := ClaudeCloakDatePinCallerScope("sk-proxy-caller-a")
	scopeB := ClaudeCloakDatePinCallerScope("sk-proxy-caller-b")
	ctxPinA := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), turn1A, scopeA)
	ctxPinB := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), turn1A, scopeB)
	if ctxPinA == ctxPinB || ctxPinA == "" {
		t.Fatalf("API-key derived caller scopes failed to isolate: A=%q B=%q", ctxPinA, ctxPinB)
	}
	wantRaw := uuid.NewSHA1(uuid.NameSpaceOID, []byte("cli-proxy-api\x00claude\x00date-pin\x00unconfirmed-session\x00"+scopeA+"\x00"+sess1)).String()
	if ctxPinA != wantRaw {
		t.Fatalf("derived key %q, want exact source UUIDv5 formula %q", ctxPinA, wantRaw)
	}

	// Malformed header falls back to metadata.user_id session UUID.
	jsonMetaPayload := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"{\"session_id\":\"` + sess1 + `\"}"}}`)
	legacyMetaPayload := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"user_abcdef_account__session_` + sess1 + `"}}`)
	badHeader := pikewayKeyHeaders("X-Claude-Code-Session-Id", "not-a-valid-uuid")
	if got := keyFor(badHeader, jsonMetaPayload, "caller-a"); got != key1 {
		t.Fatalf("malformed header + JSON metadata.user_id key = %q, want %q", got, key1)
	}
	if got := keyFor(nil, legacyMetaPayload, "caller-a"); got != key1 {
		t.Fatalf("legacy metadata.user_id key = %q, want %q", got, key1)
	}

	// Agent isolation and explicit "main" equivalence.
	subagentKey := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1, "X-Claude-Code-Agent-Id", "agent-worker-1"), turn1A, "caller-a")
	if subagentKey == "" || subagentKey == key1 {
		t.Fatalf("subagent key must differ from root key")
	}
	topMetaAgentA := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"{\"session_id\":\"` + sess1 + `\"}","agent_id":"worker-a"}}`)
	topMetaAgentB := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"{\"session_id\":\"` + sess1 + `\"}","agent_id":"worker-b"}}`)
	topMetaSubA := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"{\"session_id\":\"` + sess1 + `\"}","subagent_id":"sub-a"}}`)
	nestedMetaAgentA := []byte(`{"request":{"metadata":{"agent_id":"worker-a"}}}`)
	keyMetaA := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), topMetaAgentA, "caller-a")
	keyMetaB := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), topMetaAgentB, "caller-a")
	keyMetaSubA := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), topMetaSubA, "caller-a")
	if keyMetaA == key1 || keyMetaB == key1 || keyMetaA == keyMetaB {
		t.Fatalf("metadata.agent_id isolation failed: root=%q A=%q B=%q", key1, keyMetaA, keyMetaB)
	}
	if keyMetaSubA == key1 || keyMetaSubA == keyMetaA {
		t.Fatalf("metadata.subagent_id isolation failed")
	}
	if gotNested := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), nestedMetaAgentA, "caller-a"); gotNested != keyMetaA {
		t.Fatalf("nested request.metadata.agent_id = %q, want %q", gotNested, keyMetaA)
	}
	if gotFallbackAgent := keyFor(badHeader, topMetaAgentA, "caller-a"); gotFallbackAgent != keyMetaA {
		t.Fatalf("metadata.user_id fallback with metadata.agent_id = %q, want %q", gotFallbackAgent, keyMetaA)
	}
	mainHeaderKey := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1, "X-Claude-Code-Agent-Id", "main"), turn1A, "caller-a")
	mainMetaPayload := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"{\"session_id\":\"` + sess1 + `\",\"agent_id\":\"main\"}"}}`)
	mainTopMeta := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"{\"session_id\":\"` + sess1 + `\"}","agent_id":"main"}}`)
	if mainHeaderKey != key1 || keyFor(nil, mainMetaPayload, "caller-a") != key1 || keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1), mainTopMeta, "caller-a") != key1 {
		t.Fatalf("explicit main agent ID must equal omitted root agent key")
	}

	// Rotating X-Client-Request-Id must not override valid Claude session UUID.
	withReq1 := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1, "X-Client-Request-Id", "req-1"), turn1A, "caller-a")
	withReq2 := keyFor(pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1, "X-Client-Request-Id", "req-2"), turn3WithText, "caller-a")
	if withReq1 != key1 || withReq2 != key1 {
		t.Fatalf("X-Client-Request-Id overrode Claude session UUID")
	}

	// Stronger explicit X-Session-Id wins over Claude session UUID.
	withExplicit := keyFor(pikewayKeyHeaders("X-Session-ID", "explicit-proxy-session", "X-Claude-Code-Session-Id", sess1), turn1A, "caller-a")
	onlyExplicit := keyFor(pikewayKeyHeaders("X-Session-ID", "explicit-proxy-session"), turn1A, "caller-a")
	if withExplicit != onlyExplicit {
		t.Fatalf("X-Session-ID precedence broken: got %q want %q", withExplicit, onlyExplicit)
	}

	// Confirmed native Claude Code keeps bare native UUID unchanged.
	confirmedKey := ClaudeCloakDatePinSessionKey(ClaudeCloakDatePinKeyInput{
		Headers:             pikewayKeyHeaders("X-Claude-Code-Session-Id", sess1),
		OriginalPayload:     turn1A,
		ConfirmedClaudeCode: true,
		CallerScope:         "caller-a",
	})
	if confirmedKey != sess1 {
		t.Fatalf("confirmed native caller key = %q, want bare %q", confirmedKey, sess1)
	}
}

func TestClaudeCloakDatePinSessionKeyOpenCodeChildIsolation(t *testing.T) {
	t.Parallel()

	payload := []byte(`{"model":"claude-opus-5","messages":[{"role":"user","content":"hello"}]}`)
	keyOf := func(h http.Header) string {
		return ClaudeCloakDatePinSessionKey(ClaudeCloakDatePinKeyInput{
			Headers: h, OriginalPayload: payload, TranslatedPayload: payload, ConfirmedClaudeCode: false,
		})
	}
	parentPin := keyOf(pikewayKeyHeaders("X-Session-Id", "ses_parent_001"))
	matchingPin := keyOf(pikewayKeyHeaders("X-Session-Id", "ses_parent_001", "x-opencode-session-id", "ses_parent_001"))
	child1 := pikewayKeyHeaders("X-Session-Id", "ses_parent_001", "x-opencode-session-id", "ses_child_001")
	child1Pin := keyOf(child1)
	child1Canonical := keyOf(pikewayKeyHeaders("X-Session-Id", "ses_parent_001", "X-Opencode-Session-Id", "ses_child_001"))
	child2Pin := keyOf(pikewayKeyHeaders("X-Session-Id", "ses_parent_001", "x-opencode-session-id", "ses_child_002"))

	if parentPin == "" {
		t.Fatal("parent pin key is empty")
	}
	if matchingPin != parentPin {
		t.Fatalf("matching x-opencode-session-id changed parent key: got %q want %q", matchingPin, parentPin)
	}
	if child1Pin == "" || child1Pin == parentPin {
		t.Fatalf("child1 pin key = %q must differ from parent %q", child1Pin, parentPin)
	}
	if child1Canonical != child1Pin {
		t.Fatalf("canonical header key changed pin: %q vs %q", child1Canonical, child1Pin)
	}
	if child2Pin == "" || child2Pin == parentPin || child2Pin == child1Pin {
		t.Fatalf("child2 pin key collision")
	}
	// Resuming child directly via X-Session-Id yields the exact same pin key.
	if resumed := keyOf(pikewayKeyHeaders("X-Session-Id", "ses_child_001")); resumed != child1Pin {
		t.Fatalf("resumed child1 pin key = %q, want %q", resumed, child1Pin)
	}

	// Inputs and outbound UUID / routing affinity inputs are completely untouched.
	beforeHeaders := child1.Clone()
	beforeBody := bytes.Clone(payload)
	outboundBefore := pikewayClaudeCloakTestOutboundUUID(child1, payload)
	_ = keyOf(child1)
	if !reflect.DeepEqual(child1, beforeHeaders) {
		t.Fatalf("input headers mutated: %v -> %v", beforeHeaders, child1)
	}
	if !bytes.Equal(payload, beforeBody) {
		t.Fatalf("input payload mutated: %s -> %s", beforeBody, payload)
	}
	if outboundAfter := pikewayClaudeCloakTestOutboundUUID(child1, payload); outboundAfter != outboundBefore {
		t.Fatalf("outbound session UUID changed: %s -> %s", outboundBefore, outboundAfter)
	}
	if got := child1.Get("X-Session-Id"); got != "ses_parent_001" {
		t.Fatalf("routing affinity header changed: %q", got)
	}

	// Invalid x-opencode-session-id falls back to parent X-Session-Id key.
	for _, bad := range []string{"", "   ", "bad\nvalue", strings.Repeat("a", 257)} {
		if got := keyOf(pikewayKeyHeaders("X-Session-Id", "ses_parent_001", "x-opencode-session-id", bad)); got != parentPin {
			t.Fatalf("invalid x-opencode-session-id %q = %q, want parent %q", bad, got, parentPin)
		}
	}

	// Confirmed native caller ignores x-opencode-session-id.
	const nativeUUID = "11111111-2222-4333-8444-555555555555"
	if got := ClaudeCloakDatePinSessionKey(ClaudeCloakDatePinKeyInput{
		Headers:             pikewayKeyHeaders("X-Claude-Code-Session-Id", nativeUUID, "x-opencode-session-id", "ses_child_001"),
		OriginalPayload:     payload,
		ConfirmedClaudeCode: true,
	}); got != nativeUUID {
		t.Fatalf("confirmed native caller pin key = %q, want %q", got, nativeUUID)
	}

	// X-Session-Affinity behavior mirrors source.
	affParent := keyOf(pikewayKeyHeaders("X-Session-Affinity", "ses_aff_parent"))
	affSame := keyOf(pikewayKeyHeaders("X-Session-Affinity", "ses_aff_parent", "x-opencode-session-id", "ses_aff_parent"))
	affChild := keyOf(pikewayKeyHeaders("X-Session-Affinity", "ses_aff_parent", "x-opencode-session-id", "ses_aff_child"))
	affResumed := keyOf(pikewayKeyHeaders("X-Session-Affinity", "ses_aff_child", "x-opencode-session-id", "ses_aff_child"))
	if affSame != affParent {
		t.Fatalf("matching X-Session-Affinity key changed: %q vs %q", affSame, affParent)
	}
	if affChild == "" || affChild == affParent {
		t.Fatalf("distinct X-Session-Affinity child key not isolated")
	}
	if affResumed != affChild {
		t.Fatalf("resumed X-Session-Affinity child key = %q, want %q", affResumed, affChild)
	}

	// Standalone x-opencode-session-id produces its own stable key.
	solo := keyOf(pikewayKeyHeaders("x-opencode-session-id", "ses_solo_001"))
	if solo == "" || solo == parentPin {
		t.Fatalf("standalone x-opencode-session-id key = %q", solo)
	}
}

func TestClaudeCloakDatePinCallerScope(t *testing.T) {
	t.Parallel()
	if ClaudeCloakDatePinCallerScope("") != "" || ClaudeCloakDatePinCallerScope("  ") != "" {
		t.Fatal("blank API key must produce blank scope")
	}
	s1 := ClaudeCloakDatePinCallerScope("sk-a")
	s2 := ClaudeCloakDatePinCallerScope("sk-b")
	if len(s1) != 64 || s1 == s2 || s1 != ClaudeCloakDatePinCallerScope(" sk-a ") {
		t.Fatalf("unexpected caller scope hashing: %q %q", s1, s2)
	}
}

// pikewayClaudeCloakTestOutboundUUID models an outbound session UUID derived
// from routing affinity headers and body identity, which the date-pin key
// function must never modify.
func pikewayClaudeCloakTestOutboundUUID(h http.Header, payload []byte) string {
	seed := append([]byte(h.Get("X-Session-Id")+"\x00"), payload...)
	sum := sha256.Sum256(seed)
	return uuid.NewSHA1(uuid.NameSpaceOID, sum[:]).String()
}
