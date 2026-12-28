package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// TestFinishUndoesTentativeStickyBinding requires that a request without a
// served answer puts the earlier session binding back, and that a served one,
// or one that never moved the session, writes nothing.
func TestFinishUndoesTentativeStickyBinding(t *testing.T) {
	group := int64(4)
	for _, tc := range []struct {
		name   string
		moved  []int64                       // providers selection bound the session to
		served bool                          // an answer was delivered
		want   []scheduler.StickyReplacement // expected late changes
	}{
		{"failed after moving", []int64{8, 9}, false, []scheduler.StickyReplacement{{From: []int64{8, 9}, To: 3}}},
		{"failed on its own provider", nil, false, nil},
		{"served", []int64{8}, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []scheduler.StickyReplacement
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			session := &textSession{
				source: protocol.ProtocolAnthropicMessages, c: c, reqLog: zap.NewNop(), apiKey: &apikey.APIKey{GroupID: &group}, sessionHash: "s",
				bindings: AttemptBindings{Sessions: SessionPorts{
					StickyProviderID: func(context.Context, *int64, string) int64 { return 3 },
					ReplaceSticky: func(_ context.Context, _ *int64, _ string, change scheduler.StickyReplacement) error {
						got = append(got, change)
						return nil
					},
				}},
			}
			session.Begin()
			session.tentativeProviderIDs = tc.moved
			session.Finish(tc.served)
			require.Equal(t, tc.want, got)
		})
	}
}
