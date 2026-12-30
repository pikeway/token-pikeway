package messages_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/errorpolicy"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/messages"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestThreadNotFoundReachesClient checks that a client can recognize a lost
// thread, while other 404 responses keep the generic text and administrator
// rules keep the last word.
func TestThreadNotFoundReachesClient(t *testing.T) {
	const (
		byMessage = `{"type":"error","error":{"type":"not_found_error","message":"No thread state was found for previous_message_id msg_private_1."},"request_id":"req_private"}`
		byCode    = `{"type":"error","error":{"type":"not_found_error","message":"Gone: msg_private_1","details":{"error_code":"thread_not_found"}}}`
		otherCode = `{"type":"error","error":{"type":"not_found_error","message":"thread state previous_message_id","details":{"error_code":"file_not_found"}}}`
		model     = `{"type":"error","error":{"type":"not_found_error","message":"model: claude-private"}}`
	)
	rule := newNonFailoverPassthroughRule(http.StatusNotFound, "thread state", http.StatusConflict, "Start again")

	for _, tt := range []struct {
		name        string
		body        string
		rules       []*errorpolicy.ErrorPassthroughRule
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{name: "recognized by message", body: byMessage, wantStatus: http.StatusNotFound, wantCode: "thread_not_found", wantMessage: "previous_message_id"},
		{name: "recognized by code", body: byCode, wantStatus: http.StatusNotFound, wantCode: "thread_not_found", wantMessage: "previous_message_id"},
		{name: "another code", body: otherCode, wantStatus: http.StatusNotFound, wantMessage: "Resource not found"},
		{name: "missing model", body: model, wantStatus: http.StatusNotFound, wantMessage: "Resource not found"},
		{name: "administrator rule", body: byMessage, rules: []*errorpolicy.ErrorPassthroughRule{rule}, wantStatus: http.StatusConflict, wantMessage: "Start again"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			gatewayhttp.BindErrorPassthroughService(c, newErrorRulesTestService(tt.rules))
			target := &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, ID: 7, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeAPIKey}}

			_, err := messages.ErrorForTest(messages.NewRuntime(messages.Dependencies{}, messages.Options{}), context.Background(),
				gatewayexchange.NewMessageForwardBoundary(c, nil), target,
				&http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tt.body))})

			require.Error(t, err)
			require.True(t, gatewayhttp.IsResponseCommitted(c))
			require.Equal(t, tt.wantStatus, rec.Code)
			require.NotContains(t, rec.Body.String(), "private")
			var payload struct {
				Type  string `json:"type"`
				Error struct {
					Type    string `json:"type"`
					Message string `json:"message"`
					Details struct {
						Code string `json:"error_code"`
					} `json:"details"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
			require.Equal(t, "error", payload.Type)
			require.Equal(t, tt.wantCode, payload.Error.Details.Code)
			require.Contains(t, payload.Error.Message, tt.wantMessage)
			if tt.wantStatus == http.StatusNotFound {
				require.Equal(t, "not_found_error", payload.Error.Type)
			}
		})
	}
}
