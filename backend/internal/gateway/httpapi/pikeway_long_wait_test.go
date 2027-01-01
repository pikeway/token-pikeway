package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// pikeway_long_wait_test.go checks that clients end a turn whose capacity
// returns hours later and keep retrying a passing rate limit.

func longWaitResponse(t *testing.T, path string, source protocol.ProtocolID, status int, retryAfter string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	WriteTextFailure(c, source, nil, &failover.UpstreamFailoverError{Platform: "openai", StatusCode: status, ResponseHeaders: http.Header{"Retry-After": {retryAfter}}}, false)
	var body struct {
		Error map[string]any `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return rec, body.Error
}

func TestLongWaitEndsTheTurn(t *testing.T) {
	rec, detail := longWaitResponse(t, "/v1/responses", protocol.ProtocolOpenAIResponses, 429, "221106")
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	require.Equal(t, "false", rec.Header().Get("X-Should-Retry"))
	require.Equal(t, "221106", rec.Header().Get("Retry-After"), "gateways in front cool down by it")
	require.Equal(t, "usage_limit_reached", detail["type"])
	require.InDelta(t, time.Now().Unix()+221106, detail["resets_at"], 5)
	require.NotEmpty(t, rec.Header().Get("X-Codex-Promo-Message"))

	date := time.Now().Add(3 * time.Hour).UTC().Format(http.TimeFormat)
	rec, detail = longWaitResponse(t, "/v1/messages", protocol.ProtocolAnthropicMessages, 429, date)
	require.Equal(t, "false", rec.Header().Get("X-Should-Retry"))
	require.Equal(t, "rate_limit_error", detail["type"], "only Responses clients know the other type")
}

func TestShortWaitStaysRetryable(t *testing.T) {
	rec, detail := longWaitResponse(t, "/v1/responses", protocol.ProtocolOpenAIResponses, 429, "300")
	require.Empty(t, rec.Header().Get("X-Should-Retry"))
	require.Equal(t, "rate_limit_error", detail["type"])
	require.NotContains(t, detail, "resets_at")
}

func TestLongWaitOfAnotherFailureKeepsItsType(t *testing.T) {
	_, detail := longWaitResponse(t, "/v1/responses", protocol.ProtocolOpenAIResponses, 503, "7200")
	require.NotEqual(t, "usage_limit_reached", detail["type"])
}
