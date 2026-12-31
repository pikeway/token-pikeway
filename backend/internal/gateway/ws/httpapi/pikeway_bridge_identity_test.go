package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_bridge_identity_test.go verifies per-turn staging through the actual HTTP bridge.

func TestPikewayBridgeIdentityUsesCurrentTurn(t *testing.T) {
	for _, mode := range []string{"off", "device", "session", "full"} {
		t.Run(mode, func(t *testing.T) {
			capture := &auxiliaryHTTPRecorder{}
			executor := newWSFixture(wsFixtureInputs{options: &wsFixtureOptions{Output: gatewayexchange.OpenAIResponseOptions{MaxLineSize: gatewayhttp.OpenAIResponseDefaultMaxLineSize}}, transport: capture})
			provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{
				LoadLocation: time.LoadLocation, ID: 71, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth, Concurrency: 1,
				Credentials: map[string]any{"chatgpt_account_id": "fixture-account"},
				Extra:       map[string]any{providercore.CodexFingerprintModeExtraKey: mode, providercore.CodexFingerprintSeedExtraKey: "11111111-1111-4111-8111-111111111111"},
			}}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			c.Request.Header.Set("session-id", "client-conversation")
			c.Request.Header.Set("x-codex-turn-metadata", `{"session_id":"client-conversation","sandbox":"fixture"}`)
			var previous *openai.FingerprintIDs
			for turn := 1; turn <= 2; turn++ {
				gatewayhttp.StageCodexFingerprintIDs(c, &openai.FingerprintIDs{ProviderID: provider.Record.ID, SessionID: "stale-session"})
				capture.resp = &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(`data: {"type":"response.completed","response":{"id":"resp_fixture","model":"test-model","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n"))}
				payload := []byte(`{"type":"response.create","model":"test-model","input":"hi","client_metadata":{"session_id":"client-conversation","sandbox":"fixture"}}`)
				_, err := executor.proxyOpenAIWSHTTPBridgeTurn(t.Context(), c, wsHTTPBridgeTurnInput{Provider: provider, Token: "fixture-token", Payload: payload, PayloadBytes: len(payload), OriginalModel: "test-model", Turn: turn, WriteClient: func([]byte) error { return nil }})
				require.NoError(t, err)
				require.Same(t, provider.View(), gatewayhttp.CodexIdentityRecord(c, nil))
				ids := gatewayhttp.StagedCodexFingerprintIDs(c, provider.View())
				if mode == "off" {
					require.Nil(t, ids)
					require.Empty(t, capture.lastReq.Header.Get("x-codex-window-id"))
					continue
				}
				require.NotNil(t, ids)
				require.Equal(t, ids.InstallationID, capture.lastReq.Header.Get("x-codex-installation-id"))
				require.Equal(t, ids.InstallationID, gjson.GetBytes(capture.lastBody, "client_metadata.x-codex-installation-id").String())
				require.Equal(t, "fixture", gjson.GetBytes(capture.lastBody, "client_metadata.sandbox").String())
				if mode != "device" {
					require.NotEqual(t, "stale-session", ids.SessionID)
					require.Equal(t, ids.SessionID, capture.lastReq.Header.Get("session_id"))
					require.Equal(t, ids.SessionID, gjson.GetBytes(capture.lastBody, "client_metadata.session_id").String())
					require.Equal(t, ids.TurnID, gjson.GetBytes(capture.lastBody, "client_metadata.turn_id").String())
					require.Equal(t, ids.TurnID, gjson.Get(capture.lastReq.Header.Get("x-codex-turn-metadata"), "turn_id").String())
					if previous != nil {
						require.Equal(t, previous.SessionID, ids.SessionID)
						require.NotEqual(t, previous.TurnID, ids.TurnID)
					}
				}
				previous = ids
			}
			provider.Record.Type = capability.ProviderTypeAPIKey
			body := []byte(`{"model":"test-model","client_metadata":{"session_id":"original"}}`)
			updated, err := pikewayPrepareBridgeIdentity(c, provider, body)
			require.NoError(t, err)
			require.Equal(t, body, updated)
			provider.Record.Type = capability.ProviderTypeOAuth
			require.Nil(t, gatewayhttp.StagedCodexFingerprintIDs(c, provider.View()), "API-key preparation must clear prior OAuth staging")
		})
	}
}
