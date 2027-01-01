package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/pikeway"
)

// conversation_outbound_scenario_test.go checks dispatch history reaches the queued entry.

func TestConversationOutboundCapture(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &captureStore{}
	log := pikeway.NewConversationLog(store, captureSettings{})
	require.NoError(t, log.SaveSettings(t.Context(), pikeway.ConversationSettings{Enabled: true, RetentionDays: 1, MaxGB: 1}))
	r := gin.New()
	r.Use(ConversationMiddleware(log, func(*gin.Context) int64 { return 2 }, func(c *gin.Context) { c.Next() }))
	r.POST("/v1/messages", func(c *gin.Context) {
		CaptureConversation(c, CapturedRequest{Body: []byte(`{"messages":[]}`)})
		for _, providerID := range []int64{1, 2} {
			req := httptest.NewRequest(http.MethodPost, "https://local.invalid/v1/messages", nil).WithContext(c.Request.Context())
			req.Header.Set("User-Agent", "client/1.0.0")
			req.Header.Set("Authorization", "Bearer never-store-this")
			done := telemetry.BeginPikewayOutbound(req, providerID, telemetry.PikewayTransportSelection{})
			done(&http.Response{StatusCode: 200}, nil)
		}
		c.String(200, "ok")
	})
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/messages", nil))
	require.NoError(t, log.Start(t.Context()))
	require.NoError(t, log.Stop(t.Context()))
	require.Len(t, store.entries, 1)
	e := store.entries[0]
	require.NotContains(t, string(e.OutboundAttempts), "never-store-this")
	var snapshot telemetry.PikewayOutboundSnapshot
	require.NoError(t, json.Unmarshal(e.OutboundAttempts, &snapshot))
	require.Len(t, snapshot.Attempts, 2)
	require.Equal(t, int64(1), snapshot.Attempts[0].ProviderID)
	require.Equal(t, int64(2), snapshot.Attempts[1].ProviderID)
	require.Equal(t, int64(2), e.ProviderID)
}
