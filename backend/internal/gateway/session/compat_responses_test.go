package session

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestCompatResponses_TurnStateLifecycleAndIsolation binds opaque turn state
// across distinct provider/key/prompt keys and exercises expiration and blank
// input guards. Only matching live keys return the trimmed turn state.
func TestCompatResponses_TurnStateLifecycleAndIsolation(t *testing.T) {
	t.Parallel()

	var nilStore *CompatResponses
	require.Empty(t, nilStore.TurnState("k"))
	nilStore.BindTurnState("k", "ts")

	require.Empty(t, CompatResponseKey(1, 2, "   "))
	keyA := CompatResponseKey(1, 2, " cache-seed ")
	keyB := CompatResponseKey(1, 3, "cache-seed")
	require.NotEmpty(t, keyA)
	require.NotEqual(t, keyA, keyB)

	ttl := time.Hour
	store := &CompatResponses{TTL: func() time.Duration { return ttl }}
	store.BindTurnState(keyA, "  turn_state_1  ")
	store.BindTurnState(keyA, "   ")
	require.Equal(t, "turn_state_1", store.TurnState(keyA))
	require.Empty(t, store.TurnState(keyB))

	ttl = -time.Second
	store.BindTurnState(keyA, "turn_state_expired")
	require.Empty(t, store.TurnState(keyA))
}

// TestMessagesTurnStateIdentityFollowsHistory walks one Claude Code session
// through compaction, a subagent and a rewind. Each history with a different
// opening gets its own state, and the parent finds its state again.
func TestMessagesTurnStateIdentityFollowsHistory(t *testing.T) {
	t.Parallel()

	identity := func(messages string) string {
		return MessagesTurnStateIdentity(" session ", []byte(`{"messages":[`+messages+`]}`))
	}
	const opening = `{"role":"user","content":"Fix the parser"}`
	parent := identity(opening)
	require.NotEmpty(t, parent)
	require.Equal(t, parent, identity(opening+`,{"role":"assistant","content":"Done"},{"role":"user","content":"Now the tests"}`))
	require.Equal(t, parent, identity(`{"role":"user","content":[{"type":"text","text":"Fix the parser","cache_control":{"type":"ephemeral"}}]}`),
		"a moved cache marker does not change the history")

	histories := map[string]string{
		"compaction": `{"role":"user","content":"This session is being continued from a previous conversation."}`,
		"subagent":   `{"role":"user","content":"Review the parser"}`,
		"rewind":     `{"role":"user","content":"Rewrite the parser"}`,
	}
	for name, history := range histories {
		require.NotEmpty(t, identity(history), name)
		require.NotEqual(t, parent, identity(history), name)
	}
	require.NotEqual(t, identity(histories["compaction"]), identity(histories["subagent"]))
}

// TestMessagesTurnStateIdentityRequiresDeclaredSession repeats one opening prompt
// without a session or without text. Neither proves a continued conversation.
func TestMessagesTurnStateIdentityRequiresDeclaredSession(t *testing.T) {
	t.Parallel()

	body := []byte(`{"system":"You are an agent.","messages":[{"role":"user","content":"hello"}]}`)
	require.Empty(t, MessagesTurnStateIdentity("", body))
	require.Empty(t, MessagesTurnStateIdentity("  ", body))
	require.NotEqual(t, MessagesTurnStateIdentity("one", body), MessagesTurnStateIdentity("two", body))
	for _, body := range []string{``, `{}`, `{"system":"You are an agent.","messages":[]}`, `{"messages":[{"role":"user","content":[{"type":"image"}]}]}`} {
		require.Empty(t, MessagesTurnStateIdentity("session", []byte(body)), body)
	}
}
