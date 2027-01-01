package gemini

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
)

// TestBuildRequestDescribesGeneration checks what billing learns from a built
// request: the Google API that receives it, its model, the time of sending, and
// whether the client refused cache writes. Counting tokens generates nothing.
func TestBuildRequestDescribesGeneration(t *testing.T) {
	sent := time.Date(2027, time.January, 12, 8, 0, 0, 0, time.UTC)
	const body = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	const refusing = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"cacheControl":{"mode":"OFF"}}`
	vertex := func(action string, _ bool) (string, error) {
		return "https://us-central1-aiplatform.googleapis.com/v1/projects/p/locations/us-central1/publishers/google/models/gemini-4-neon:" + action, nil
	}
	token := func(project string) func(context.Context) (TokenSnapshot, error) {
		return func(context.Context) (TokenSnapshot, error) {
			return TokenSnapshot{AccessToken: "token", ProjectID: project}, nil
		}
	}
	for _, tc := range []struct {
		name, action, body string
		plan               RequestPlan
		want               google.GenerationRequest
	}{
		{name: "developer API", plan: RequestPlan{Mode: APIKeyCredential, BaseURL: func() string { return "https://generativelanguage.googleapis.com" }}, want: google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: sent}},
		{name: "stream", action: "streamGenerateContent", plan: RequestPlan{Mode: APIKeyCredential, UpstreamStream: true, BaseURL: func() string { return "https://generativelanguage.googleapis.com" }}, want: google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: sent}},
		{name: "client refuses writes", body: refusing, plan: RequestPlan{Mode: APIKeyCredential, BaseURL: func() string { return "https://generativelanguage.googleapis.com" }}, want: google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", CacheWriteOff: true, SentAt: sent}},
		{name: "relay", plan: RequestPlan{Mode: APIKeyCredential, BaseURL: func() string { return "https://relay.example.com" }}, want: google.GenerationRequest{Model: "gemini-4-neon", SentAt: sent}},
		{name: "vertex", plan: RequestPlan{Mode: VertexAPIKeyCredential, VertexURL: vertex}, want: google.GenerationRequest{Surface: google.VertexSurface, Model: "gemini-4-neon", SentAt: sent}},
		{name: "AI Studio OAuth", plan: RequestPlan{Mode: OAuthCredential, Token: token(""), BaseURL: func() string { return "https://generativelanguage.googleapis.com" }}, want: google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: sent}},
		{name: "Code Assist", plan: RequestPlan{Mode: OAuthCredential, Token: token("project")}, want: google.GenerationRequest{Model: "gemini-4-neon", SentAt: sent}},
		{name: "count", action: "countTokens", plan: RequestPlan{Mode: APIKeyCredential, BaseURL: func() string { return "https://generativelanguage.googleapis.com" }}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := tc.plan
			plan.Native, plan.Model, plan.Action = true, "gemini-4-neon", tc.action
			if plan.Action == "" {
				plan.Action = "generateContent"
			}
			plan.APIKey = func() string { return "key" }
			plan.ValidateURL = func(value string) (string, error) { return value, nil }
			plan.Now = func() time.Time { return sent }
			if tc.body == "" {
				tc.body = body
			}
			req, _, err := BuildRequest(t.Context(), []byte(tc.body), plan)
			require.NoError(t, err)
			got, _ := req.Context().Value(generationRequestContextKey{}).(google.GenerationRequest)
			require.Equal(t, tc.want, got)
		})
	}
}

// TestExecuteKeepsGenerationRequest checks that the description of the sent
// request survives a complete answer and a stream that breaks after usage.
func TestExecuteKeepsGenerationRequest(t *testing.T) {
	want := google.GenerationRequest{Surface: google.GeminiAPISurface, Model: "gemini-4-neon", SentAt: time.Unix(1, 0)}
	const usage = `"usageMetadata":{"promptTokenCount":9000,"candidatesTokenCount":2}`
	for _, stream := range []bool{false, true} {
		for _, kind := range []string{"native", "messages", "chat", "responses"} {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"parts":[{"text":"hi"}]}}],`+usage+"}\n\n")
					return
				}
				_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],`+usage+`}`)
			}))
			var closes atomic.Int32
			target, input := localTarget(t, server, kind, stream, &closes)
			build := target.Exchange.Build
			target.Exchange.Build = func(ctx context.Context) (*http.Request, string, error) {
				req, header, err := build(ctx)
				if err != nil {
					return nil, "", err
				}
				return req.WithContext(context.WithValue(ctx, generationRequestContextKey{}, want)), header, nil
			}
			result, _ := (Executor{}).Execute(t.Context(), input, &executeSink{})
			server.Close()
			require.Equal(t, want, result.GoogleRequest, "%s stream=%t", kind, stream)
			require.Equal(t, 9000, result.Usage.InputTokens, "%s stream=%t", kind, stream)
			require.Zero(t, result.Usage.CacheCreationInputTokens, "the upstream reported no writes")
		}
	}
}
