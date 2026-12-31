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
	"github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	gatewaycaptureadapter "github.com/TokenFlux/TokenRouter/internal/gateway/provider/capture"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/selection"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/provider"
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

// TestSuccessBindsCompactionToServingProvider requires that the item of a
// served compaction leads the next request to the provider that produced it,
// and that other answers bind nothing extra.
func TestSuccessBindsCompactionToServingProvider(t *testing.T) {
	group := int64(4)
	body := []byte(`{"model":"m"}`)
	for _, compacted := range []bool{true, false} {
		got := map[string]scheduler.StickyReplacement{}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", nil)
		if compacted {
			gatewayhttp.RecordOpenAICompaction(c, []byte(`{"output":[{"type":"compaction","encrypted_content":"cipher"}]}`))
		}
		session := &textSession{
			source: protocol.ProtocolOpenAIResponses, c: c, reqLog: zap.NewNop(), apiKey: &apikey.APIKey{GroupID: &group}, sessionHash: "s", body: body,
			provider: gatewayprovider.NewExecutionProvider(&provider.Record{ID: 9}),
			result:   &execution.Observation{},
			bindings: AttemptBindings{Sessions: SessionPorts{
				ReplaceSticky: func(_ context.Context, _ *int64, hash string, change scheduler.StickyReplacement) error {
					got[hash] = change
					return nil
				},
			}},
		}
		session.bindCompaction()
		if !compacted {
			require.Empty(t, got)
			continue
		}
		next := []byte(`{"model":"m","input":[{"type":"compaction","encrypted_content":"cipher"}]}`)
		require.Equal(t, map[string]scheduler.StickyReplacement{
			gatewayhttp.GenerateOpenAISessionHash(c, next): {To: 9, Absent: true},
		}, got)
	}
}

// TestSuccessRemembersSessionFamily leaves the serving provider for sessions
// this one spawns, and leaves nothing after a failed answer.
func TestSuccessRemembersSessionFamily(t *testing.T) {
	group := int64(4)
	for _, served := range []bool{true, false} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Set("api_key", &apikey.APIKey{ID: 7, GroupID: &group})
		gatewayhttp.ResolveClientSession(c, []byte(`{"session_id":"parent"}`))
		got := map[string]int64{}
		session := &textSession{
			source: protocol.ProtocolAnthropicMessages, c: c, reqLog: zap.NewNop(), apiKey: &apikey.APIKey{ID: 7, GroupID: &group},
			provider: gatewayprovider.NewExecutionProvider(&provider.Record{ID: 9}),
			result:   &execution.Observation{},
			bindings: AttemptBindings{Sessions: SessionPorts{
				RememberFamily: func(ctx context.Context, groupID *int64, providerID int64) error {
					require.Equal(t, &group, groupID)
					for _, name := range requeststate.SessionFamilyFromContext(ctx).Own {
						got[name] = providerID
					}
					return nil
				},
			}},
		}
		if !served {
			session.result.OpenAIWSMode, session.result.UpstreamTerminalEvent = true, "response.failed"
		}
		session.Success()
		if served {
			require.Equal(t, map[string]int64{"family:" + scheduler.DeriveSessionHash("key:7|parent"): 9}, got)
		} else {
			require.Empty(t, got)
		}
	}
}

// TestSelectionReasonReachesUsageRecord selects twice for one request. The
// second selection retries the same provider and must not replace the reason,
// and the record names the field that identified the session, not its value.
func TestSelectionReasonReachesUsageRecord(t *testing.T) {
	group := int64(4)
	for body, want := range map[string]*telemetry.SessionResolution{
		`{"session_id":"secret-id"}`:                       {Source: "session_id", Declared: true, Selection: gatewayprovider.SelectedForNewSession},
		`{"messages":[{"role":"user","content":"hello"}]}`: {Source: "inferred", Selection: gatewayprovider.SelectedForNewSession},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		key := &apikey.APIKey{ID: 7, GroupID: &group, User: &identity.User{ID: 3}}
		c.Set("api_key", key)
		gatewayhttp.ResolveClientSession(c, []byte(body))
		reasons := []string{gatewayprovider.SelectedForNewSession, ""}
		session := &textSession{
			source: protocol.ProtocolAnthropicMessages, c: c, reqLog: zap.NewNop(), apiKey: key, sessionHash: "s", body: []byte(body),
			result: &execution.Observation{},
			bindings: AttemptBindings{Support: &gatewayhttp.AttemptResources{}, Selection: SelectionPorts{
				SelectText: func(context.Context, selection.TextRequest) (*gatewayprovider.SelectionResult, scheduler.PlatformDecision, error) {
					reason := reasons[0]
					reasons = reasons[1:]
					return &gatewayprovider.SelectionResult{Provider: gatewayprovider.NewExecutionProvider(&provider.Record{ID: 9}), SessionReason: reason}, scheduler.PlatformDecision{}, nil
				},
			}},
		}
		for _, pin := range []int64{0, 9} {
			_, err := session.Select(nil, pin)
			require.NoError(t, err)
		}
		input := session.captureCompletion(gatewaycaptureadapter.OpenAICapture{Result: session.result})
		require.Equal(t, want, input.SessionResolution)
	}
}
