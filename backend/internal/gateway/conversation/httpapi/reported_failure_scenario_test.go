package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// TestOtherFailureAfterClientLeft checks that a failure the upstream reported
// still counts against the provider when the client closes the connection on
// reading it. Every other error of a departed client stays without penalty, and
// nothing is written after the client has gone.
func TestOtherFailureAfterClientLeft(t *testing.T) {
	const delivered = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"server_error\",\"message\":\"boom\"}}\n\n"

	for _, tt := range []struct {
		name        string
		err         error
		writeFailed bool // the reader noticed the departure before the request context
		want        int
	}{
		{name: "failure event", err: errors.New("upstream response failed: boom"), want: 1},
		{name: "in-band error", err: &upstream.InBandError{Status: http.StatusBadGateway}, want: 1},
		{name: "failure event after a failed write", err: errors.New("upstream response failed: boom"), writeFailed: true, want: 1},
		{name: "rejected request", err: &upstream.InBandError{Status: http.StatusBadRequest}},
		{name: "canceled", err: context.Canceled},
		{name: "failure caused by the cancellation", err: &upstream.InBandError{Status: http.StatusBadGateway, Cause: context.Canceled}},
		{name: "broken transport", err: fmt.Errorf("read upstream stream: %w", io.ErrUnexpectedEOF)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
			c.Header("Content-Type", "text/event-stream")
			_, err := c.Writer.WriteString(delivered)
			require.NoError(t, err)

			samples, observed := 0, 0
			started := true
			b := &textSession{
				source: protocol.ProtocolOpenAIResponses,
				bindings: testAttemptBindings(AttemptBindings{Selection: SelectionPorts{
					ReportSelection: func(_ *gatewayprovider.SelectionResult, _ int64, _ string, success bool, _ *int) {
						require.False(t, success)
						samples++
					},
					ObserveOpenAIProviderHealthFailure: func(context.Context, *gatewayprovider.ExecutionProvider, error) bool {
						observed++
						return true
					},
				}}),
				c:             c,
				apiKey:        &apikey.APIKey{ID: 1},
				reqModel:      "gpt-6",
				forwardModel:  "gpt-6",
				reqLog:        zap.NewNop(),
				streamStarted: &started,
				provider:      gatewayprovider.NewExecutionProvider(&provider.Record{ID: 9, Platform: capability.PlatformOpenAI}),
			}
			if tt.writeFailed {
				b.result = &execution.Observation{ClientDisconnect: true}
			} else {
				cancel()
			}

			b.OtherFailure(tt.err)

			require.Equal(t, tt.want, samples)
			require.Equal(t, tt.want, observed)
			require.Equal(t, delivered, rec.Body.String())
			require.Equal(t, http.StatusOK, c.Writer.Status())
		})
	}
}
