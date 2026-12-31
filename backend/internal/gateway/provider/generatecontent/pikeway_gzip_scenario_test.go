package generatecontent_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/generatecontent"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_gzip_scenario_test.go covers Antigravity conversion, dispatch and gzip-aware capture.

func TestPikewayAntigravityGatewaySendsReplayableGzip(t *testing.T) {
	calls := 0
	stub := &queuedHTTPUpstreamStub{
		responses: []*http.Response{antigravityCompatSuccessResponse()},
		onCall: func(req *http.Request, _ *queuedHTTPUpstreamStub) {
			calls++
			require.Equal(t, "gzip", req.Header.Get("Content-Encoding"))
			wire, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, int64(len(wire)), req.ContentLength)
			reader, err := gzip.NewReader(bytes.NewReader(wire))
			require.NoError(t, err)
			decoded, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.NoError(t, reader.Close())
			envelope := decodeCapturedAntigravityEnvelope(t, decoded)
			require.Equal(t, "gemini-3.1-pro-high", envelope.Model)
			replay, err := req.GetBody()
			require.NoError(t, err)
			replayed, err := io.ReadAll(replay)
			require.NoError(t, err)
			require.NoError(t, replay.Close())
			require.Equal(t, wire, replayed)
		},
	}
	svc := newAntigravityCompatibilityFixture(generatecontent.Options{}, stub)
	unified := &gatewayexchange.UnifiedTextExecutor{Antigravity: &gatewayexchange.AntigravityExecutor{Runtime: svc}}
	provider := newAntigravityCompatProvider(capability.ProviderTypeOAuth)
	body := []byte(`{"model":"gemini-3.1-pro-high","max_tokens":32,"messages":[{"role":"user","content":"Explain stable replayable streaming uploads."}]}`)
	c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/messages", body)
	result, err := unified.Exchange(t.Context(), c, provider, gatewayexchange.TextExchange{Source: protocol.ProtocolAnthropicMessages, Body: body, MappedModel: "gemini-3.1-pro-high"})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 1, calls)
	require.Len(t, stub.requestBodies, 1)
	require.Equal(t, "gemini-3.1-pro-high", decodeCapturedAntigravityEnvelope(t, stub.requestBodies[0]).Model)
}
