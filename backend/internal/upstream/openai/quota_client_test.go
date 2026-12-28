package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// TestQuotaClientReportsRevokedToken distinguishes a revoked bearer token from
// other rejections, including Agent Identity requests that carry no bearer.
func TestQuotaClientReportsRevokedToken(t *testing.T) {
	for _, test := range []struct {
		name    string // rejection variant
		status  int    // upstream status
		body    string // upstream error body
		agent   bool   // Agent Identity authentication
		revoked bool   // expected cause
	}{
		{"revoked code", 401, `{"error":{"code":"token_revoked","message":"no"}}`, false, true},
		{"invalidated code", 401, `{"error":{"code":"token_invalidated"}}`, false, true},
		{"known message", 401, `{"error":{"message":"Encountered invalidated oauth token for user"}}`, false, true},
		{"expired token", 401, `{"error":{"code":"token_expired","message":"expired"}}`, false, false},
		{"other status", 403, `{"error":{"code":"token_revoked"}}`, false, false},
		{"agent identity", 401, `{"error":{"code":"token_revoked"}}`, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &QuotaClient{Options: QuotaClientOptions{
				Available: true, UserAgent: "fixture",
				URL:             func(string, map[string]string) (string, error) { return "https://quota.example/usage", nil },
				Authenticate:    func(context.Context) (string, string, error) { return "Bearer fixture", "", nil },
				ProviderHeaders: func(http.Header) {},
				Do: func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}, nil
				},
				IsAgentIdentity: func() bool { return test.agent },
				RecoverTask:     func(context.Context, string) error { return nil },
				Redact:          func(_ context.Context, body []byte) []byte { return body },
				Failure:         func(int, string) {},
			}}
			_, err := client.GetJSON(t.Context(), "/usage", nil)
			require.Error(t, err)
			if test.revoked {
				require.ErrorIs(t, err, wire.ErrQuotaTokenRevoked)
			} else {
				require.NotErrorIs(t, err, wire.ErrQuotaTokenRevoked)
			}
		})
	}
}
