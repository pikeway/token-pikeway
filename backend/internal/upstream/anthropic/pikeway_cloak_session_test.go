package anthropic

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// pikeway_cloak_session_test.go verifies credential-scoped UUIDv4 session derivation and turn-1 root anchoring.

func assertClaudeCloakUUIDv4(t *testing.T, value string) {
	t.Helper()
	parsed, err := uuid.Parse(value)
	require.NoError(t, err, "expected UUID %q", value)
	require.Equal(t, uuid.Version(4), parsed.Version(), "expected UUIDv4 for %q", value)
	require.Equal(t, uuid.RFC4122, parsed.Variant(), "expected RFC4122 variant for %q", value)
	require.Equal(t, parsed.String(), value, "expected canonical UUID spelling")
}

func TestPikewayClaudeCloakCredentialScopePriority(t *testing.T) {
	validDevice := strings.Repeat("AB", 32)
	in := ClaudeCloakCredentialInput{
		ID:          " cred-id ",
		Index:       "idx-1",
		AccountUUID: "acct-uuid",
		DeviceIDs:   []string{"bad", validDevice},
		FileName:    "cred.json",
		APIKey:      "sk-secret-token",
	}
	require.Equal(t, "id:cred-id", ClaudeCloakCredentialScope(in))

	in.ID = " "
	require.Equal(t, "index:idx-1", ClaudeCloakCredentialScope(in))

	in.Index = ""
	require.Equal(t, "account:acct-uuid", ClaudeCloakCredentialScope(in))

	in.AccountUUID = ""
	require.Equal(t, "device:"+strings.ToLower(validDevice), ClaudeCloakCredentialScope(in))

	in.DeviceIDs = []string{"xyz"}
	require.Equal(t, "file:cred.json", ClaudeCloakCredentialScope(in))

	in.FileName = ""
	scope := ClaudeCloakCredentialScope(in)
	require.True(t, strings.HasPrefix(scope, "key:"), scope)
	require.Len(t, scope, len("key:")+32)
	require.NotContains(t, scope, "sk-secret-token")
	require.Equal(t, scope, ClaudeCloakCredentialScope(in))

	in.APIKey = "  "
	require.Empty(t, ClaudeCloakCredentialScope(in))
	require.Empty(t, ClaudeCloakCredentialScope(ClaudeCloakCredentialInput{}))
}

func TestPikewayClaudeCloakSessionTurnOneRootStability(t *testing.T) {
	turn1 := []byte(`{"model":"claude-sonnet-4-6","system":[{"type":"text","text":"sys prompt"}],"messages":[{"role":"user","content":"opening question"}]}`)
	turn2 := []byte(`{"model":"claude-sonnet-4-6","system":[{"type":"text","text":"sys prompt"}],"messages":[{"role":"user","content":"opening question"},{"role":"assistant","content":"first answer"},{"role":"user","content":"follow up"}]}`)
	turn3 := []byte(`{"model":"claude-sonnet-4-6","system":[{"type":"text","text":"sys prompt"}],"messages":[{"role":"user","content":"opening question"},{"role":"assistant","content":"first answer"},{"role":"user","content":"follow up"},{"role":"assistant","content":"second answer"},{"role":"user","content":"third question"}]}`)

	credA := ClaudeCloakCredentialInput{ID: "cred-a", APIKey: "token-a-1"}
	credARefreshed := ClaudeCloakCredentialInput{ID: "cred-a", APIKey: "token-a-2-rotated"}
	credB := ClaudeCloakCredentialInput{ID: "cred-b", APIKey: "token-b-1"}

	s1 := DeriveClaudeCloakSessionUUID(credA, nil, turn1, turn1, false)
	s2 := DeriveClaudeCloakSessionUUID(credA, nil, turn2, turn2, false)
	s3 := DeriveClaudeCloakSessionUUID(credA, nil, turn3, turn3, false)
	sRefresh := DeriveClaudeCloakSessionUUID(credARefreshed, nil, turn2, turn2, false)
	sB1 := DeriveClaudeCloakSessionUUID(credB, nil, turn1, turn1, false)

	for _, sid := range []string{s1, s2, s3, sRefresh, sB1} {
		assertClaudeCloakUUIDv4(t, sid)
	}
	require.Equal(t, s1, s2, "session UUID must stay anchored on turn-1 root across turns")
	require.Equal(t, s2, s3)
	require.Equal(t, s1, sRefresh, "OAuth access token rotation under same credential ID must not rotate session")
	require.NotEqual(t, s1, sB1, "different credentials must derive isolated sessions for the same conversation")

	// count_tokens payloads omit max_tokens/stream fields; identical message root yields identical session.
	countBody := []byte(`{"model":"claude-sonnet-4-6","system":[{"type":"text","text":"sys prompt"}],"messages":[{"role":"user","content":"opening question"}]}`)
	require.Equal(t, s1, DeriveClaudeCloakSessionUUID(credA, nil, countBody, countBody, false))
}

func TestPikewayClaudeCloakSessionUnconfirmedSignalStripping(t *testing.T) {
	nativeSession := "33333333-4444-4555-8666-777777777777"
	body := []byte(`{"model":"claude-sonnet-4-6","metadata":{"user_id":"{\"device_id\":\"d\",\"session_id\":\"` + nativeSession + `\"}"},"messages":[{"role":"user","content":"hello"}]}`)
	headers := http.Header{"X-Claude-Code-Session-Id": {nativeSession}}

	confirmed := DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{ID: "cred-a"}, headers, body, body, true)
	require.Equal(t, nativeSession, confirmed, "confirmed native caller keeps its native session UUID")

	unconfirmed := DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{ID: "cred-a"}, headers, body, body, false)
	assertClaudeCloakUUIDv4(t, unconfirmed)
	require.NotEqual(t, nativeSession, unconfirmed, "unconfirmed caller must not pass through native session UUID")

	// Unconfirmed derivation with X-Claude-Code-Session-Id must match stripping it from an empty-header request.
	noHeader := DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{ID: "cred-a"}, nil, body, body, false)
	require.Equal(t, noHeader, unconfirmed, "stripped native header must not influence unconfirmed session identity")

	// Non-Claude explicit session signals still anchor unconfirmed identity across turns.
	affinity := http.Header{"X-Session-Affinity": {"aff-session-42"}}
	turn1 := []byte(`{"model":"m","messages":[{"role":"user","content":"q1"}]}`)
	turn2 := []byte(`{"model":"m","messages":[{"role":"user","content":"q1"},{"role":"assistant","content":"a1"},{"role":"user","content":"q2"}]}`)
	require.Equal(t,
		DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{ID: "c"}, affinity, turn1, turn1, false),
		DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{ID: "c"}, affinity, turn2, turn2, false),
	)
	require.NotEqual(t, unconfirmed,
		DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{ID: "cred-a"}, affinity, body, body, false))

	// Inputs remain unmodified.
	require.Equal(t, nativeSession, headers.Get("X-Claude-Code-Session-Id"))
	require.Contains(t, string(body), nativeSession)
}

func TestPikewayClaudeCloakSessionFallbackRules(t *testing.T) {
	turn1 := []byte(`{"model":"m","messages":[{"role":"user","content":"root prompt"}]}`)
	turn2 := []byte(`{"model":"m","messages":[{"role":"user","content":"root prompt"},{"role":"assistant","content":"reply"},{"role":"user","content":"next"}]}`)

	// No credential scope still derives deterministic UUIDv4 anchored on turn-1 root.
	noCred1 := DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{}, nil, turn1, turn1, false)
	noCred2 := DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{}, nil, turn2, turn2, false)
	assertClaudeCloakUUIDv4(t, noCred1)
	require.Equal(t, noCred1, noCred2)

	// Anonymous bare API-key credentials fall back to hashed key scope and stay isolated.
	keyA := ClaudeCloakCredentialInput{APIKey: "sk-ant-api-bare-a"}
	keyB := ClaudeCloakCredentialInput{APIKey: "sk-ant-api-bare-b"}
	require.NotEqual(t,
		DeriveClaudeCloakSessionUUID(keyA, nil, turn1, turn1, false),
		DeriveClaudeCloakSessionUUID(keyB, nil, turn1, turn1, false),
	)

	// Empty history without explicit session identity falls back to a fresh random UUIDv4.
	emptyBody := []byte(`{"model":"m","messages":[]}`)
	rand1 := DeriveClaudeCloakSessionUUID(keyA, nil, emptyBody, emptyBody, false)
	rand2 := DeriveClaudeCloakSessionUUID(keyA, nil, emptyBody, emptyBody, false)
	assertClaudeCloakUUIDv4(t, rand1)
	assertClaudeCloakUUIDv4(t, rand2)
	require.NotEqual(t, rand1, rand2)

	// Translated payload supplies identity when original payload has none.
	translated := []byte(`{"model":"m","messages":[{"role":"user","content":"from translation"}]}`)
	fromTranslated := DeriveClaudeCloakSessionUUID(keyA, nil, emptyBody, translated, false)
	require.Equal(t,
		DeriveClaudeCloakSessionUUID(keyA, nil, emptyBody, translated, false),
		fromTranslated,
	)
	require.NotEqual(t, rand1, fromTranslated)

	// Non-UUID explicit identity on confirmed native path hashes deterministically; claude: prefix UUID normalizes.
	const rawID = "55555555-5555-4555-8555-555555555555"
	claudePrefixHeader := http.Header{"X-Claude-Code-Session-Id": {"claude:" + rawID}}
	require.Equal(t, rawID, DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{}, claudePrefixHeader, nil, nil, true))

	opaqueHeader := http.Header{"X-Claude-Code-Session-Id": {"opaque-session-name"}}
	opaque1 := DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{}, opaqueHeader, nil, nil, true)
	assertClaudeCloakUUIDv4(t, opaque1)
	require.Equal(t, opaque1, DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{}, opaqueHeader, nil, nil, true))

	// JSON metadata.user_id session is read for confirmed callers.
	uidJSON, err := json.Marshal(map[string]string{"device_id": strings.Repeat("a", 64), "session_id": rawID})
	require.NoError(t, err)
	metaBody, err := json.Marshal(map[string]any{"metadata": map[string]any{"user_id": string(uidJSON)}, "messages": []map[string]any{{"role": "user", "content": "hi"}}})
	require.NoError(t, err)
	require.Equal(t, rawID, DeriveClaudeCloakSessionUUID(ClaudeCloakCredentialInput{}, nil, metaBody, metaBody, true))
}
