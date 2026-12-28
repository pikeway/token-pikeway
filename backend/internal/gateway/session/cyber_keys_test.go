package session

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// cyber_keys_test.go verifies internal transcript lookup-key derivation,
// continuation prefix matching, and full history coverage.

// TestDeriveOpenAICyberTranscriptLookupKeys checks that continuation lookup
// keys contain an earlier model-generated prefix and cover every prefix of a
// long history in oldest-to-newest order.
func TestDeriveOpenAICyberTranscriptLookupKeys(t *testing.T) {
	hit := []byte(`{"messages":[{"role":"user","content":"setup"},{"role":"assistant","content":"ready"},{"role":"user","content":"trigger"}]}`)
	continuation := []byte(`{"messages":[{"role":"user","content":"setup"},{"role":"assistant","content":"ready"},{"role":"user","content":"different trigger"},{"role":"assistant","content":"blocked"},{"role":"user","content":"continue"}]}`)
	hitKeys := CyberSessionTranscriptBlockKeys(77, hit)
	require.Len(t, hitKeys, 2)
	require.Contains(t, deriveOpenAICyberTranscriptBlockKeys(77, continuation).lookupKeys, hitKeys[1])

	messages := make([]map[string]string, 300)
	for i := range messages {
		messages[i] = map[string]string{"role": "user", "content": "message-" + strconv.Itoa(i)}
	}
	body, err := json.Marshal(map[string]any{"messages": messages})
	require.NoError(t, err)

	keys := deriveOpenAICyberTranscriptBlockKeys(77, body).lookupKeys
	require.Len(t, keys, 300)

	firstBody, err := json.Marshal(map[string]any{"messages": messages[:1]})
	require.NoError(t, err)
	firstPrefix := deriveOpenAICyberTranscriptBlockKeys(77, firstBody).lookupKeys
	require.Equal(t, firstPrefix[len(firstPrefix)-1], keys[0])

	fullKey := CyberSessionTranscriptBlockKeys(77, body)[0]
	require.Equal(t, fullKey, keys[len(keys)-1])
}
