package exchange

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// openai_response_stream_options_test.go covers options derived from the client.

// TestPrivateEventsStayWithCodexClients shows events of the Codex backend only to
// Codex, on both Responses stream readers.
func TestPrivateEventsStayWithCodexClients(t *testing.T) {
	for _, tc := range []struct {
		userAgent, originator string
		hidden                bool
	}{
		{userAgent: "codex_cli_rs/0.200.0 (Linux)"},
		{userAgent: "custom", originator: "codex_exec"},
		{userAgent: "grok-build/1.0.70", hidden: true},
		{hidden: true},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Request.Header.Set("User-Agent", tc.userAgent)
		c.Request.Header.Set("originator", tc.originator)
		for _, passthrough := range []bool{false, true} {
			options := (&OpenAIResponseOutput{}).sharedStreamOptions(t.Context(), c, nil, passthrough)
			require.Equal(t, tc.hidden, options.HidePrivateEvents, tc.userAgent)
		}
	}
}
