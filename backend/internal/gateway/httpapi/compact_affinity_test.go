package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestOpenAICompactionHashMatchesNextRequest requires that the hash bound after
// a compaction is the one the next request without a session ID derives, with
// and without Grok's model qualification.
func TestOpenAICompactionHashMatchesNextRequest(t *testing.T) {
	const compacted = `{"output":[{"type":"compaction","encrypted_content":"cipher"}]}`
	next := []byte(`{"model":"m","input":[{"type":"compaction","encrypted_content":"cipher"},{"role":"user","content":"go on"}]}`)
	for _, grok := range []bool{false, true} {
		request := func(path string) *gin.Context {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, path, nil)
			return c
		}
		c := request("/v1/responses/compact")
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(compacted))}
		ObserveOpenAICompaction(c, resp)
		_, err := io.Copy(io.Discard, resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())

		want := openAISessionHashFromSeed(c.GetString(openAICompactionSeedKey), next, grok)
		require.NotEmpty(t, want)
		require.Equal(t, want, OpenAICompactionSessionHash(c, []byte(`{"model":"m"}`), grok))
		if !grok {
			require.Equal(t, want, GenerateOpenAISessionHash(request("/v1/responses"), next))
		}

		// An explicit session still wins over the item.
		explicit := request("/v1/responses")
		explicit.Request.Header.Set("session_id", "mine")
		require.NotEqual(t, want, GenerateOpenAISessionHash(explicit, next))

		// The next attempt forgets what another provider produced.
		ObserveOpenAICompaction(c, &http.Response{Body: http.NoBody})
		require.Empty(t, OpenAICompactionSessionHash(c, next, grok))
	}
}

// TestOpenAICompactionObservesCompactRequestsOnly requires that ordinary
// responses keep their reader.
func TestOpenAICompactionObservesCompactRequestsOnly(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	resp := &http.Response{Body: http.NoBody}
	ObserveOpenAICompaction(c, resp)
	require.Equal(t, http.NoBody, resp.Body)
}
