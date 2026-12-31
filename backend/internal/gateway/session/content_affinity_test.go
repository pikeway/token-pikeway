package session

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// decodeAffinity decodes body as a client request of proto.
func decodeAffinity(t *testing.T, proto protocol.ProtocolID, body string) *ir.Request {
	t.Helper()
	req, err := convert.DecodeRequest(proto, []byte(body))
	require.NoError(t, err)
	return req
}

// TestContentDigestIgnoresWireDifferences requires one digest for the same
// conversation in different protocols and spellings, and another one as soon
// as its content differs.
func TestContentDigestIgnoresWireDifferences(t *testing.T) {
	chat := decodeAffinity(t, protocol.ProtocolOpenAIChatCompletions, `{"model":"m","messages":[
		{"role":"user","content":"weather?"},
		{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get","arguments":"{\"a\":1,\"b\":2}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"sunny"}]}`)
	messages := decodeAffinity(t, protocol.ProtocolAnthropicMessages, `{"model":"other","max_tokens":9,"messages":[
		{"role":"user","content":[{"type":"text","text":"weather?","cache_control":{"type":"ephemeral"}}]},
		{"role":"assistant","content":[{"type":"thinking","thinking":"hm","signature":"sig"},{"type":"tool_use","id":"call_1","name":"get","input":{"b":2,"a":1}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"sunny"}]}]}`)
	digest := ContentDigest(chat.Messages)
	require.NotEmpty(t, digest)
	require.Equal(t, digest, ContentDigest(messages.Messages))
	require.Empty(t, ContentDigest(nil))

	messages.Messages[1].Parts[1].Call.CallID = "call_2"
	require.NotEqual(t, digest, ContentDigest(messages.Messages))
}

// TestContentDigestSeparatesFields requires that moving text across a part
// boundary changes the digest.
func TestContentDigestSeparatesFields(t *testing.T) {
	text := func(parts ...string) []ir.Message {
		message := ir.Message{Role: ir.RoleUser}
		for _, part := range parts {
			message.Parts = append(message.Parts, ir.Part{Kind: ir.PartText, Text: part})
		}
		return []ir.Message{message}
	}
	require.NotEqual(t, ContentDigest(text("ab", "c")), ContentDigest(text("a", "bc")))
	require.NotEqual(t, ContentDigest(text("abc")), ContentDigest(text("ab", "c")))
}

// TestContentDigestChainFindsLongestPrefix continues a bound conversation whose
// earlier turns lost their thinking and changed spelling, and starts another
// one with the same instructions.
func TestContentDigestChainFindsLongestPrefix(t *testing.T) {
	chain := func(body string) string {
		req := decodeAffinity(t, protocol.ProtocolAnthropicMessages, body)
		return ContentDigestChain(req.System, req.Messages)
	}
	first := chain(`{"model":"m","max_tokens":9,"system":"rules","messages":[{"role":"user","content":"one"}]}`)
	require.Len(t, strings.Split(first, "-"), 2)
	next := chain(`{"model":"m","max_tokens":9,"system":[{"type":"text","text":"rules"}],"messages":[
		{"role":"user","content":[{"type":"text","text":"one"}]},{"role":"assistant","content":"two"},{"role":"user","content":"three"}]}`)
	other := chain(`{"model":"m","max_tokens":9,"system":"rules","messages":[{"role":"user","content":"unrelated"}]}`)

	cache := NewAnthropicPromptCache(nil)
	cache.Bind(1, 2, first, "key", "", time.Hour)
	key, matched := cache.Find(1, 2, next)
	require.Equal(t, "key", key)
	require.Equal(t, first, matched)
	key, _ = cache.Find(1, 2, other)
	require.Empty(t, key, "shared instructions are not a shared conversation")
	key, _ = cache.Find(1, 3, next)
	require.Empty(t, key, "another API key does not share the binding")
	require.Empty(t, chain(`{"model":"m","max_tokens":9,"system":"rules","messages":[]}`))
}
