package ws

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestResponseChainBranchesAndEviction follows two continuation branches from a
// Codex Persistent activation and verifies FIFO eviction once capacity fills.
// Each branch must retain its own pre-policy and post-policy labels, while
// evicted IDs lose local ownership without disturbing newer continuations.
func TestResponseChainBranchesAndEviction(t *testing.T) {
	chain := NewResponseChain(true)
	chain.limit = 3

	start := []byte(`{"reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}}]}`)
	chain.Record("resp_1", start, new("persistent"))
	require.True(t, chain.Owns("resp_1"))

	delta := []byte(`{"previous_response_id":"resp_1","reasoning":{"effort":"low"},"input":[{"role":"user","content":"continue"}]}`)
	chain.Record("resp_2", delta, chain.RequestedReasoningEffort(delta, true))

	branch := []byte(`{"previous_response_id":"resp_1","reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"medium"}}]}`)
	chain.Record("resp_3", branch, new("high"))

	follow := []byte(`{"previous_response_id":"resp_3","reasoning":{"effort":"low"}}`)
	require.Equal(t, new("high"), chain.RequestedReasoningEffort(follow, true))
	require.Equal(t, new("medium"), chain.ReasoningEffort(follow, true))
	require.Equal(t, "medium", chain.RoutingEffort(follow, true))

	next := []byte(`{"previous_response_id":"resp_2","reasoning":{"effort":"low"}}`)
	features, err := chain.Inspect(next)
	require.NoError(t, err)
	require.True(t, features.Persistent)
	require.True(t, features.InheritedEffort)
	require.True(t, features.Codex)

	_, bgErr := chain.Inspect([]byte(`{"previous_response_id":"resp_2","background":"true","reasoning":{"effort":"low"}}`))
	require.ErrorContains(t, bgErr, "background mode")

	// Recording a fourth response must evict resp_1 while keeping resp_2 and resp_3.
	chain.Record(fmt.Sprintf("resp_%d", 4), follow, chain.RequestedReasoningEffort(follow, true))
	require.False(t, chain.Owns("resp_1"))
	require.True(t, chain.Owns("resp_2"))
	require.True(t, chain.Owns("resp_3"))
	require.True(t, chain.Owns("resp_4"))
}

// TestResponseChainDeliveredItems remembers delivered items up to the limit and
// then replaces the oldest, while a completed response also counts as delivered.
func TestResponseChainDeliveredItems(t *testing.T) {
	chain := NewResponseChain(false)
	chain.Record("resp_1", []byte(`{}`), nil)
	require.True(t, chain.Delivered("resp_1"))
	require.False(t, chain.Delivered("msg_0"))

	chain.RecordItems([]string{"msg_0", "msg_1", "msg_0"})
	require.True(t, chain.Delivered("msg_0"))
	require.False(t, chain.Owns("msg_0"), "an item is not a response")
	for i := range maxConnDeliveredItems - 1 {
		chain.RecordItems([]string{fmt.Sprintf("msg_%d", i+2)})
	}
	require.False(t, chain.Delivered("msg_0"))
	require.True(t, chain.Delivered("msg_1"))
	require.True(t, chain.Delivered(fmt.Sprintf("msg_%d", maxConnDeliveredItems)))
	require.Len(t, chain.items, maxConnDeliveredItems)

	var absent *ResponseChain
	absent.RecordItems([]string{"msg_0"})
	require.False(t, absent.Delivered("msg_0"))
}
