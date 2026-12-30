package gemini

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// pikeway_vertex.go adapts Vertex API keys to the shared Vertex request builder.
// A request-local credential snapshot bypasses token exchange while the original
// builder retains URL selection, normalization and candidate-count metadata.

const (
	VertexAPIKeyCredential CredentialMode = "vertex_apikey"
)

// BuildRequest dispatches Vertex API keys while retaining the shared request builder.
func BuildRequest(ctx context.Context, body []byte, plan RequestPlan) (*http.Request, string, error) {
	if plan.Mode != VertexAPIKeyCredential {
		return buildRequest(ctx, body, plan)
	}
	if plan.APIKey == nil {
		return nil, "", errors.New("vertex api_key not configured")
	}
	key := strings.TrimSpace(plan.APIKey())
	if key == "" {
		return nil, "", errors.New("vertex api_key not configured")
	}
	if plan.VertexURL == nil {
		return nil, "", errors.New("Vertex URL builder not configured")
	}
	plan.Mode = ServiceAccountCredential
	plan.Token = func(context.Context) (TokenSnapshot, error) { return TokenSnapshot{}, nil }
	apply := plan.ApplyHeaders
	plan.ApplyHeaders = func(headers http.Header) {
		headers.Del("Authorization")
		headers.Set("x-goog-api-key", key)
		if apply != nil {
			apply(headers)
		}
	}
	return buildRequest(ctx, body, plan)
}
