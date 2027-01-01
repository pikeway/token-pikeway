package antigravity

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_cloak_prompt_id_test.go covers deterministic per-credential prompt_id
// derivation, cross-account failover remapping and stale-copy removal, follow-up
// and keepalive stability, same-account preservation, and prompt header sync.

func TestRemapAntigravityPromptIDForCredential(t *testing.T) {
	const raw = "33333333-1111-4222-8333-444444444444"
	a1 := RemapAntigravityPromptIDForCredential("auth-a", raw)
	a2 := RemapAntigravityPromptIDForCredential("  auth-a  ", "  "+raw+"  ")
	b1 := RemapAntigravityPromptIDForCredential("auth-b", raw)

	parsed, err := uuid.Parse(a1)
	require.NoError(t, err)
	require.Equal(t, uuid.Version(5), parsed.Version())
	require.Equal(t, a1, a2, "remap must be stable and trim whitespace")
	require.NotEqual(t, raw, a1)
	require.NotEqual(t, a1, b1, "different credentials must not share a remapped prompt_id")
	require.Equal(t, "", RemapAntigravityPromptIDForCredential("auth-a", "   "))
	require.Equal(t, RemapAntigravityPromptIDForCredential("auth-b", "a-b"), RemapAntigravityPromptIDForCredential("auth-b", " a:b "))

	// Salt loop avoids caller-supplied collision candidates and rawID itself.
	avoided := RemapAntigravityPromptIDForCredential("auth-b", raw, a1, b1)
	require.NotEqual(t, a1, avoided)
	require.NotEqual(t, b1, avoided)
	require.NotEqual(t, raw, avoided)
}

func TestApplyAntigravityPromptIDFailoverCrossAccount(t *testing.T) {
	const (
		cascadeA = "11111111-aaaa-4bbb-8ccc-111111111111"
		trajA    = "22222222-dddd-4eee-8fff-222222222222"
		promptA  = "33333333-1111-4222-8333-444444444444"
	)
	original := []byte(`{
		"requestType": "agent",
		"request": {
			"labels": {
				"cascade_id": "` + cascadeA + `",
				"trajectory_id": "` + trajA + `",
				"prompt_id": "` + promptA + `"
			},
			"contents": [{"role": "user", "parts": [{"text": "hello"}]}]
		}
	}`)

	// Same-account requests leave the native body untouched.
	same, err := ApplyAntigravityPromptIDFailover(original, "account-A", false)
	require.NoError(t, err)
	require.Equal(t, original, same)

	// Failover to B carrying stale copies in top-level and X-Aicode-Prompt-Id slots.
	dirty := []byte(`{
		"requestType": "agent",
		"labels": {"prompt_id": "` + promptA + `", "X-Aicode-Prompt-Id": "` + promptA + `"},
		"request": {
			"labels": {
				"cascade_id": "` + cascadeA + `",
				"root_cascade_id": "` + cascadeA + `",
				"trajectory_id": "` + trajA + `",
				"prompt_id": "` + promptA + `",
				"X-Aicode-Prompt-Id": "` + promptA + `"
			},
			"contents": [{"role": "user", "parts": [{"text": "failover"}]}]
		}
	}`)
	bTurn1, err := ApplyAntigravityPromptIDFailover(dirty, "account-B", true)
	require.NoError(t, err)
	promptB := gjson.GetBytes(bTurn1, "request.labels.prompt_id").String()
	require.NotEmpty(t, promptB)
	require.NotEqual(t, promptA, promptB)
	require.Equal(t, promptB, RemapAntigravityPromptIDForCredential("account-B", promptA))
	require.False(t, gjson.GetBytes(bTurn1, "labels.prompt_id").Exists())
	require.False(t, gjson.GetBytes(bTurn1, "request.labels.X-Aicode-Prompt-Id").Exists())
	require.False(t, gjson.GetBytes(bTurn1, "labels.X-Aicode-Prompt-Id").Exists())
	require.NotEqual(t, cascadeA, promptB)
	require.NotEqual(t, trajA, promptB)
	require.Equal(t, "failover", gjson.GetBytes(bTurn1, "request.contents.0.parts.0.text").String())

	// Follow-up turn and keepalive on B stay pinned to the same remapped prompt_id.
	followUp := []byte(`{"request":{"labels":{"cascade_id":"` + cascadeA + `","prompt_id":"` + promptA + `"},"contents":[]}}`)
	for range 5 {
		next, errApply := ApplyAntigravityPromptIDFailover(followUp, "account-B", true)
		require.NoError(t, errApply)
		require.Equal(t, promptB, gjson.GetBytes(next, "request.labels.prompt_id").String())
	}

	kaBody := []byte(`{"request":{"labels":{"prompt_cache_keep_alive":"true","cascade_id":"` + cascadeA + `","prompt_id":"` + promptA + `"},"contents":[{"role":"user","parts":[{"text":"."}]}]}}`)
	kaOut, err := ApplyAntigravityPromptIDFailover(kaBody, "account-B", true)
	require.NoError(t, err)
	require.Equal(t, promptB, gjson.GetBytes(kaOut, "request.labels.prompt_id").String())
	kaOut2, err := ApplyAntigravityPromptIDFailover(kaBody, "account-B", true)
	require.NoError(t, err)
	require.Equal(t, kaOut, kaOut2)

	// Missing prompt_id is never fabricated, but stale copies are still removed.
	noPrompt := []byte(`{"request":{"labels":{"cascade_id":"` + cascadeA + `","X-Aicode-Prompt-Id":"` + promptA + `"}}}`)
	noPromptOut, err := ApplyAntigravityPromptIDFailover(noPrompt, "account-B", true)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(noPromptOut, "request.labels.prompt_id").Exists())
	require.False(t, gjson.GetBytes(noPromptOut, "request.labels.X-Aicode-Prompt-Id").Exists())

	// Top-level-only prompt_id is remapped into request.labels.prompt_id.
	topOnly := []byte(`{"labels":{"prompt_id":"prompt-top-only-1"},"request":{"labels":{"cascade_id":"casc-top-1"}}}`)
	topOut, err := ApplyAntigravityPromptIDFailover(topOnly, "account-B", true)
	require.NoError(t, err)
	require.NotEmpty(t, gjson.GetBytes(topOut, "request.labels.prompt_id").String())
	require.NotEqual(t, "prompt-top-only-1", gjson.GetBytes(topOut, "request.labels.prompt_id").String())
	require.False(t, gjson.GetBytes(topOut, "labels.prompt_id").Exists())

	// Returning to A with crossAccount=false preserves Account A's original prompt_id.
	backToA, err := ApplyAntigravityPromptIDFailover(original, "account-A", false)
	require.NoError(t, err)
	require.Equal(t, promptA, gjson.GetBytes(backToA, "request.labels.prompt_id").String())

	// Cross-account switch back to A with A's emitted ID is distinct from B's remap.
	backOnAFromRaw, err := ApplyAntigravityPromptIDFailover(original, "account-A", true)
	require.NoError(t, err)
	require.NotEqual(t, promptB, gjson.GetBytes(backOnAFromRaw, "request.labels.prompt_id").String())

	// Invalid JSON fails closed on cross-account rewrites.
	_, err = ApplyAntigravityPromptIDFailover([]byte(`{"request":`), "account-B", true)
	require.Error(t, err)
}

func TestSyncAntigravityPromptIDHeader(t *testing.T) {
	h := http.Header{}
	h.Set(AICodePromptIDHeader, "stale-from-account-a")
	body := []byte(`{"request":{"labels":{"prompt_id":" remapped-b "}}}`)
	SyncAntigravityPromptIDHeader(h, body)
	require.Equal(t, "remapped-b", h.Get(AICodePromptIDHeader))

	SyncAntigravityPromptIDHeader(h, []byte(`{"request":{"labels":{}}}`))
	require.Empty(t, h.Get(AICodePromptIDHeader))

	h.Set(AICodePromptIDHeader, "old")
	SyncAntigravityPromptIDHeader(h, []byte(`{"request":{"labels":{"prompt_id":"bad\r\nvalue"}}}`))
	require.Empty(t, h.Get(AICodePromptIDHeader))

	SyncAntigravityPromptIDHeader(nil, body)
}
