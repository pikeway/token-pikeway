package gemini

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// pikeway_vertex_test.go checks API-key request actions, header isolation and image execution.

func TestPikewayVertexAPIKeyRequestActions(t *testing.T) {
	for _, action := range []string{"generateContent", "streamGenerateContent", "countTokens"} {
		plan := RequestPlan{
			Mode: VertexAPIKeyCredential, Native: true, Action: action, UpstreamStream: action == "streamGenerateContent", APIKey: func() string { return " vertex-key " },
			Token: func(context.Context) (TokenSnapshot, error) {
				t.Fatal("API key request exchanged a token")
				return TokenSnapshot{}, nil
			},
			VertexURL: func(got string, stream bool) (string, error) {
				require.Equal(t, action, got)
				require.Equal(t, action == "streamGenerateContent", stream)
				return "https://aiplatform.googleapis.com/v1/publishers/google/models/model:" + got, nil
			},
		}
		req, _, err := BuildRequest(t.Context(), []byte(`{"contents":[{"parts":[{"text":"hello"}]}]}`), plan)
		require.NoError(t, err)
		require.Equal(t, "vertex-key", req.Header.Get("x-goog-api-key"))
		require.Empty(t, req.Header.Get("Authorization"))
		require.NotContains(t, req.URL.String(), "vertex-key")
		plan.APIKey = func() string { return " " }
		_, _, err = BuildRequest(t.Context(), nil, plan)
		require.ErrorContains(t, err, "api_key")
	}
}

func TestPikewayVertexAPIKeyImage(t *testing.T) {
	const response = `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"}}]}}]}`
	result, err := GenerateImagesDetailed(t.Context(), []byte(`{"contents":[{"parts":[{"text":"draw"}]}]}`), ImageOptions{
		Request: RequestPlan{Mode: VertexAPIKeyCredential, Model: "gemini-image", APIKey: func() string { return "key" }, VertexURL: func(action string, stream bool) (string, error) {
			require.Equal(t, "generateContent", action)
			require.False(t, stream)
			return "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-image:generateContent", nil
		}},
		Do: func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "key", req.Header.Get("x-goog-api-key"))
			require.Empty(t, req.Header.Get("Authorization"))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
		},
		Response: upstream.NewImageResponse(protocol.ImageLimits{}),
	})
	require.NoError(t, err)
	require.Len(t, result.Outputs, 1)
}
