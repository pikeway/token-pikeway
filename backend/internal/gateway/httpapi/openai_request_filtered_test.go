package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// openai_request_filtered_test.go covers HTTP writer, commitment, and header guards.

func TestOpenAIRequestFilteredHTTPReplaySafe(t *testing.T) {
	body := []byte(`{"model":"gpt-5.1","input":"hello","store":false}`)
	newContext := func() (*gin.Context, *httptest.ResponseRecorder) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		return c, rec
	}
	c, _ := newContext()
	require.True(t, OpenAIRequestFilteredReplaySafe(c, body, false))

	for _, header := range []string{"X-Codex-Turn-State", "x-codex-beta-features", "Conversation_Id", "Session_Id", "X-OpenAI-Internal-Codex-Responses-Lite"} {
		c, _ := newContext()
		c.Request.Header.Set(header, "opaque")
		require.False(t, OpenAIRequestFilteredReplaySafe(c, body, false), header)
	}

	c, _ = newContext()
	MarkResponseCommitted(c)
	require.False(t, OpenAIRequestFilteredReplaySafe(c, body, false))

	c, rec := newContext()
	_, _ = c.Writer.Write([]byte("partial"))
	require.True(t, c.Writer.Written() || rec.Body.Len() > 0)
	require.False(t, OpenAIRequestFilteredReplaySafe(c, body, false))

	c, _ = newContext()
	require.False(t, OpenAIRequestFilteredReplaySafe(c, body, true))
}
