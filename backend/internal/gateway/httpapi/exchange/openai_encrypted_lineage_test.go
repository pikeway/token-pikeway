package exchange

import (
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
)

// Named ciphertext is remembered for every session of one API key and provider; a
// rejection the upstream did not attribute stays in its session.
func TestEncryptedLineageScopes(t *testing.T) {
	lineage := &OpenAIEncryptedLineage{
		Store: session.NewOpenAIWSStateStore(nil),
		TTL:   func() time.Duration { return time.Hour },
	}
	withKey := func(id int64) *gin.Context {
		c := &gin.Context{}
		c.Set("api_key", &apikey.APIKey{ID: id})
		return c
	}
	owner := withKey(1)
	lineage.Mark(owner, 5, "first", 10, []string{"named"}, true)
	lineage.Mark(owner, 5, "first", 10, []string{"guessed"}, false)

	first := lineage.Digests(owner, 5, "first", 10)
	require.Contains(t, first, "named")
	require.Contains(t, first, "guessed")
	second := lineage.Digests(owner, 5, "second", 10)
	require.Contains(t, second, "named")
	require.NotContains(t, second, "guessed")
	require.Empty(t, lineage.Digests(owner, 5, "first", 11), "another provider may read the ciphertext")
	require.Empty(t, lineage.Digests(withKey(2), 5, "second", 10), "another API key has its own history")
}
