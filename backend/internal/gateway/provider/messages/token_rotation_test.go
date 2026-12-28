package messages

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// tokenCheckingTransport answers 200 only for one accepted token.
type tokenCheckingTransport struct {
	accepted string   // token answered with 200
	sent     []string // authorization and body of every request
}

// Do is unused by Messages exchanges.
func (t *tokenCheckingTransport) Do(req *http.Request, proxyURL string, id int64, concurrency int) (*http.Response, error) {
	return t.DoWithTLS(req, proxyURL, id, concurrency, nil)
}

// DoWithTLS records the request and compares its token.
func (t *tokenCheckingTransport) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	authorization := req.Header["authorization"][0]
	t.sent = append(t.sent, authorization+" "+string(body))
	status := http.StatusUnauthorized
	if authorization == "Bearer "+t.accepted {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Body: http.NoBody, Header: http.Header{}}, nil
}

// TestSendRetriesSupersededToken replaces the stored token while a request with
// the previous one is in flight. The request is repeated once with the new
// token; a rejection without a newer token is returned unchanged.
func TestSendRetriesSupersededToken(t *testing.T) {
	for name, tc := range map[string]struct {
		stored string   // token found after the rejection
		status int      // status seen by the caller
		sent   []string // requests seen by the upstream
	}{
		"rotated": {stored: "new", status: http.StatusOK, sent: []string{"Bearer old body", "Bearer new body"}},
		"current": {stored: "", status: http.StatusUnauthorized, sent: []string{"Bearer old body"}},
	} {
		t.Run(name, func(t *testing.T) {
			transport := &tokenCheckingTransport{accepted: "new"}
			runtime := NewRuntime(Dependencies{
				Transport: transport,
				Credentials: &provider.MessageCredentialSource{RotatedClaude: func(_ context.Context, _ *provider.Record, rejected string) string {
					require.Equal(t, "old", rejected)
					return tc.stored
				}},
			}, Options{})
			request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://upstream.invalid/v1/messages", strings.NewReader("body"))
			require.NoError(t, err)
			request.Header["authorization"] = []string{"Bearer old"}
			token := "old"
			target := &gatewayprovider.ExecutionProvider{Record: provider.Record{ID: 1, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeSetupToken}}

			resp, err := runtime.send(request, "", target, nil, &token)

			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, tc.status, resp.StatusCode)
			require.Equal(t, tc.sent, transport.sent)
		})
	}
}
