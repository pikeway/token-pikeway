package openai

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// TestTurnMetadataStaysASCII rewrites a header whose client escaped a non-ASCII
// workspace path. The new header holds ASCII only and decodes to the same path.
func TestTurnMetadataStaysASCII(t *testing.T) {
	headers := http.Header{}
	headers.Set(clientmeta.CodexTurnMetadataHeader, `{"cwd":"/home/\u9879\u76ee/\ud83d\ude80","turn_id":"old"}`)
	RewriteCodexTurnMetadataFields(headers, map[string]any{"turn_id": "new"})

	got := headers.Get(clientmeta.CodexTurnMetadataHeader)
	for i := range len(got) {
		require.Less(t, got[i], byte(0x7f))
	}
	var decoded map[string]string
	require.NoError(t, json.Unmarshal([]byte(got), &decoded))
	require.Equal(t, map[string]string{"cwd": "/home/\u9879\u76ee/\U0001f680", "turn_id": "new"}, decoded)
}
