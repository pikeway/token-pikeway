package anthropic

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_cloak_prompt_id_test.go checks deterministic prompt ID scoping and billing/header mirroring helpers.

func TestPikewayClaudeCloakPromptIDPureDerivation(t *testing.T) {
	base := DeriveClaudeCloakPromptID("id:cred-a", "sess-1", "hello")
	assertClaudeCloakUUIDv4(t, base)
	require.Equal(t, base, DeriveClaudeCloakPromptID("id:cred-a", "sess-1", "hello"))
	require.NotEqual(t, base, DeriveClaudeCloakPromptID("id:cred-b", "sess-1", "hello"))
	require.NotEqual(t, base, DeriveClaudeCloakPromptID("id:cred-a", "sess-2", "hello"))
	require.NotEqual(t, base, DeriveClaudeCloakPromptID("id:cred-a", "sess-1", "hello!"))
}

func TestPikewayClaudeCloakRequestPromptIDStabilityAndIsolation(t *testing.T) {
	turn1 := []byte(`{"model":"claude-sonnet-4-6","max_tokens":64,"messages":[{"role":"user","content":"hello prompt"}]}`)
	turn2 := []byte(`{"model":"claude-sonnet-4-6","max_tokens":64,"messages":[{"role":"user","content":"hello prompt"},{"role":"assistant","content":"hi"},{"role":"user","content":"follow up"}]}`)
	countTokensBody := []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hello prompt"}]}`)

	credA := ClaudeCloakCredentialInput{ID: "oauth-a", AccountUUID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", APIKey: "token-1"}
	credARefreshed := ClaudeCloakCredentialInput{ID: "oauth-a", AccountUUID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", APIKey: "token-2"}
	credB := ClaudeCloakCredentialInput{ID: "oauth-b", APIKey: "token-b"}
	sess1 := http.Header{"X-Session-Affinity": {"33333333-3333-4333-8333-333333333333"}}
	sess2 := http.Header{"X-Session-Affinity": {"44444444-4444-4444-8444-444444444444"}}

	p1 := DeriveClaudeCloakRequestPromptID(credA, sess1, turn1)
	p2 := DeriveClaudeCloakRequestPromptID(credA, sess1, turn2)
	pCount := DeriveClaudeCloakRequestPromptID(credA, sess1, countTokensBody)
	pRefresh := DeriveClaudeCloakRequestPromptID(credARefreshed, sess1, turn2)
	pOtherCred := DeriveClaudeCloakRequestPromptID(credB, sess1, turn1)
	pOtherSess := DeriveClaudeCloakRequestPromptID(credA, sess2, turn1)

	assertClaudeCloakUUIDv4(t, p1)
	require.Equal(t, p1, p2, "multi-turn prompt ID must stay stable on one credential/session")
	require.Equal(t, p1, pCount, "Messages and count_tokens paths must derive the same prompt ID")
	require.Equal(t, p1, pRefresh, "token refresh under the same credential ID must not rotate prompt ID")
	require.NotEqual(t, p1, pOtherCred, "prompt IDs must differ across credentials")
	require.NotEqual(t, p1, pOtherSess, "prompt IDs must differ across sessions on one credential")

	// Without explicit session headers, turns still share prompt ID while credentials isolate it.
	noHdr1 := DeriveClaudeCloakRequestPromptID(credA, nil, turn1)
	noHdr2 := DeriveClaudeCloakRequestPromptID(credA, nil, turn2)
	require.Equal(t, noHdr1, noHdr2)
	require.NotEqual(t, noHdr1, DeriveClaudeCloakRequestPromptID(credB, nil, turn1))

	// Lazy device pool population after account scope exists does not shift prompt ID.
	withDevice := credA
	withDevice.DeviceIDs = []string{strings.Repeat("f", 64)}
	require.Equal(t, p1, DeriveClaudeCloakRequestPromptID(withDevice, sess1, turn1))

	// Anonymous bare API keys with a shared non-Claude session header remain credential-isolated.
	bareHeaders := http.Header{"X-Session-ID": {"shared-session"}}
	bareA := DeriveClaudeCloakRequestPromptID(ClaudeCloakCredentialInput{APIKey: "sk-bare-a"}, bareHeaders, turn1)
	bareB := DeriveClaudeCloakRequestPromptID(ClaudeCloakCredentialInput{APIKey: "sk-bare-b"}, bareHeaders, turn1)
	assertClaudeCloakUUIDv4(t, bareA)
	require.NotEqual(t, bareA, bareB)

	// Empty body remains deterministic and yields a valid UUIDv4.
	empty1 := DeriveClaudeCloakRequestPromptID(credA, nil, []byte(`{"model":"m"}`))
	empty2 := DeriveClaudeCloakRequestPromptID(credA, nil, []byte(`{"model":"m"}`))
	assertClaudeCloakUUIDv4(t, empty1)
	require.Equal(t, empty1, empty2)
}

func TestPikewayClaudeCloakFirstUserMessageTextSelection(t *testing.T) {
	dateReminder := claudeCloakDateReminderTextPrefix + "2027-01-01</system-reminder>"
	contextReminder := "<system-reminder>workspace context</system-reminder>"
	body, err := json.Marshal(map[string]any{
		"messages": []map[string]any{
			{"role": "system", "content": "system"},
			{"role": "user", "content": []map[string]string{
				{"type": "text", "text": dateReminder},
				{"type": "text", "text": contextReminder},
				{"type": "text", "text": "first real text"},
				{"type": "text", "text": "second text"},
			}},
			{"role": "user", "content": "later user message"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "first real text", ClaudeCloakFirstUserMessageText(body))

	// String content returns whole string even if empty, and stops at first user message.
	require.Equal(t, "raw string", ClaudeCloakFirstUserMessageText([]byte(`{"messages":[{"role":"user","content":"raw string"},{"role":"user","content":"later"}]}`)))
	require.Empty(t, ClaudeCloakFirstUserMessageText([]byte(`{"messages":[{"role":"user","content":[{"type":"image","source":{}}]},{"role":"user","content":"second user"}]}`)))
	require.Empty(t, ClaudeCloakFirstUserMessageText([]byte(`{"messages":[{"role":"assistant","content":"only assistant"}]}`)))
	require.Empty(t, ClaudeCloakFirstUserMessageText(nil))
	require.Empty(t, ClaudeCloakFirstUserMessageText([]byte(`not json`)))
}

func TestPikewayClaudeCloakPromptIDCarriers(t *testing.T) {
	h := http.Header{
		"X-Claude-Code-Prompt-Id": {"old"},
		"X-CLAUDE-CODE-PROMPT-ID": {"older"},
		"X-App":                   {"cli"},
	}
	SetClaudeCloakPromptIDHeader(h, "prompt-123")
	require.Len(t, h, 2)
	require.Equal(t, "prompt-123", GetHeaderRaw(h, claudeCloakPromptIDHeaderName))
	require.Empty(t, h["X-Claude-Code-Prompt-Id"])
	require.Equal(t, "cli", h.Get("X-App"))
	require.NotPanics(t, func() { SetClaudeCloakPromptIDHeader(nil, "x") })

	body := []byte(`{"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.321.abc; cc_entrypoint=cli;"},{"type":"text","text":"user system prompt"}],"messages":[{"role":"user","content":"hi"}]}`)
	updated := UpsertClaudeCloakBillingPromptID(body, "11111111-2222-4333-8444-555555555555")
	text := gjson.GetBytes(updated, "system.0.text").String()
	require.Contains(t, text, "cc_prompt_id=11111111-2222-4333-8444-555555555555;")
	require.Equal(t, 1, strings.Count(text, "cc_prompt_id="))
	require.Equal(t, "user system prompt", gjson.GetBytes(updated, "system.1.text").String())
	require.Equal(t, gjson.GetBytes(body, "messages").Raw, gjson.GetBytes(updated, "messages").Raw)

	replaced := UpsertClaudeCloakBillingPromptID(updated, "22222222-3333-4444-8555-666666666666")
	text2 := gjson.GetBytes(replaced, "system.0.text").String()
	require.Contains(t, text2, "cc_prompt_id=22222222-3333-4444-8555-666666666666;")
	require.NotContains(t, text2, "11111111-2222-4333-8444-555555555555")
	require.Equal(t, 1, strings.Count(text2, "cc_prompt_id="))

	// String-form billing system and newline-suffixed block both update cleanly.
	strSystem := []byte(`{"system":"x-anthropic-billing-header: cc_version=2.1.321.abc; cc_entrypoint=cli;\nKeep line","messages":[{"role":"user","content":"hi"}]}`)
	strUpdated := UpsertClaudeCloakBillingPromptID(strSystem, "p-9")
	strText := gjson.GetBytes(strUpdated, "system").String()
	require.Contains(t, strText, " cc_prompt_id=p-9;")
	require.True(t, strings.HasSuffix(strText, "\nKeep line"), strText)
	require.Equal(t, string(strSystem), string(UpsertClaudeCloakBillingPromptID(strSystem, "")))

	// Lookalike keys in non-billing text are untouched.
	nonBilling := []byte(`{"system":[{"type":"text","text":"my_cc_prompt_id=keep;"}],"messages":[]}`)
	require.Equal(t, string(nonBilling), string(UpsertClaudeCloakBillingPromptID(nonBilling, "changed")))
}
