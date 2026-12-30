package exchange

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/errorpolicy"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewaytestkit "github.com/TokenFlux/TokenRouter/internal/gateway/testkit"
)

// pikeway_messages_error_test.go covers structured code scope and rejects message-prefix inference.

func TestPikewayMessagesStructuredCode(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{`"code":"upstream_error",`, "upstream_error"},
		{`"code":"unsupported_parameter",`, "unsupported_parameter"},
		{`"code":"invalid_function_parameters",`, "invalid_function_parameters"},
		{`"code":"internal_customer_123",`, ""},
		{`"code":42,`, ""},
		{"", ""},
	} {
		body := []byte(`{"error":{` + tc.field + `"message":"[code=upstream_error] rejected"}}`)
		require.Equal(t, tc.want, pikewayMessagesErrorCode(body))
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		wrote := pikewayWriteMessagesCode(c, "openai", 400, 400, body, "invalid_request_error", "rejected")
		require.Equal(t, tc.want != "", wrote)
		if wrote {
			require.Equal(t, tc.want, gjson.Get(w.Body.String(), "error.code").String())
		}
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		require.False(t, pikewayWriteMessagesCode(c, "openai", 400, 400, []byte(`{"error":{"code":"upstream_error"}}`), "invalid_request_error", "rejected"))
	}
}

func TestPikewayMessagesCodeRuleAndCommittedStream(t *testing.T) {
	body := []byte(`{"error":{"code":"upstream_error","message":"rejected"}}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	rules := gatewaytestkit.ErrorRules([]*errorpolicy.ErrorPassthroughRule{gatewaytestkit.NonFailoverRule(http.StatusBadRequest, "rejected", http.StatusTeapot, "custom")})
	gatewayhttp.BindErrorPassthroughService(c, rules)
	require.False(t, pikewayWriteMessagesCode(c, "openai", 400, 400, body, "invalid_request_error", "rejected"))
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.WriteHeaderNow()
	require.False(t, pikewayWriteMessagesCode(c, "openai", 400, 400, body, "invalid_request_error", "rejected"))
	require.Empty(t, w.Body.String())
}
