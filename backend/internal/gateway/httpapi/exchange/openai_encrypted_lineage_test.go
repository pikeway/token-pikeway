package exchange

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
)

// Named ciphertext is remembered for every session of one API key and provider; a
// rejection the upstream did not attribute stays in its session.
func TestEncryptedLineageScopes(t *testing.T) {
	lineage := &OpenAIEncryptedLineage{
		Store: session.NewOpenAIWSStateStore(nil),
		TTL:   func() time.Duration { return time.Hour },
	}
	request := func(key int64, body string) *gin.Context {
		c := &gin.Context{Request: httptest.NewRequest(http.MethodPost, "/v1/responses", nil)}
		c.Set("api_key", &apikey.APIKey{ID: key})
		gatewayhttp.ResolveClientSession(c, []byte(body))
		return c
	}
	const firstTurn, laterTurn = `{"input":"first"}`, `{"input":[{"role":"user","content":"first"},{"role":"assistant","content":"done"}]}`
	owner := request(1, firstTurn)
	lineage.Mark(owner, 5, 10, []string{"named"}, true)
	lineage.Mark(owner, 5, 10, []string{"guessed"}, false)

	first := lineage.Digests(request(1, laterTurn), 5, 10)
	require.Contains(t, first, "named")
	require.Contains(t, first, "guessed")
	second := lineage.Digests(request(1, `{"input":"second"}`), 5, 10)
	require.Contains(t, second, "named")
	require.NotContains(t, second, "guessed")
	require.Empty(t, lineage.Digests(owner, 5, 11), "another provider may read the ciphertext")
	require.Empty(t, lineage.Digests(request(2, firstTurn), 5, 10), "another API key has its own history")
}
