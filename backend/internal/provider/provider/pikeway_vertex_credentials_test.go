package provider

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikewayVertexProbeTransport captures probe headers and returns a key-echoing error.
type pikewayVertexProbeTransport struct {
	request *http.Request
	fail    bool
}

// TestVertexAPIKeyConfiguration checks Express, project routing and SA isolation.
func TestVertexAPIKeyConfiguration(t *testing.T) {
	for _, project := range []string{"", "my-project"} {
		value := &providercore.Record{
			Platform: capability.PlatformGemini, Type: capability.ProviderTypeServiceAccount,
			Credentials: map[string]any{
				"auth_mode": "apikey", "api_key": "secret-key", "project_id": project, "location": "us-central1",
				"service_account_json": `{"project_id":"stale-project","client_email":"old@example.invalid","private_key":"secret"}`,
			},
		}
		require.NoError(t, ValidateVertexConfiguration(value))
		target, err := BuildVertexGeminiRecordURL(value, "gemini-2.5-flash", "streamGenerateContent", true)
		require.NoError(t, err)
		if project == "" {
			require.Equal(t, "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-2.5-flash:streamGenerateContent?alt=sse", target)
		} else {
			require.Equal(t, "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-2.5-flash:streamGenerateContent?alt=sse", target)
		}
		value.Credentials["api_key"] = "  "
		require.ErrorContains(t, ValidateVertexConfiguration(value), "api_key")
		value.Credentials["api_key"] = "secret-key"
		value.Platform = capability.PlatformAnthropic
		require.ErrorContains(t, ValidateVertexConfiguration(value), "requires service account")
		delete(value.Credentials, "auth_mode")
		require.NoError(t, ValidateVertexConfiguration(value))
		value.Credentials["service_account_json"] = `{"private_key":"do-not-expose"}`
		err = ValidateVertexConfiguration(value)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "do-not-expose")
	}
}

func (s *pikewayVertexProbeTransport) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	s.request = req
	if s.fail {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("rejected vertex-key"))}, nil
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hello\"}]}}]}\n\ndata: [DONE]\n\n"))}, nil
}

// TestPikewayVertexAPIKeyProbe checks both endpoints with no token source and redacted errors.
func TestPikewayVertexAPIKeyProbe(t *testing.T) {
	for _, project := range []string{"", "my-project"} {
		for _, fail := range []bool{false, true} {
			value := &providercore.Record{
				Platform: capability.PlatformGemini, Type: capability.ProviderTypeServiceAccount,
				Credentials: map[string]any{"auth_mode": "apikey", "api_key": "vertex-key", "project_id": project, "location": "us-central1"},
			}
			transport := &pikewayVertexProbeTransport{fail: fail}
			executor := &GeminiProviderTest{Transport: transport}
			sink := &geminiTestSinkFixture{}
			err := executor.Target(value).Execute(context.Background(), providercore.PreparedTestRequest{TestRequest: providercore.TestRequest{Model: "gemini-2.5-flash", Prompt: "hello"}, TestType: providercore.ProviderTestTypeText}, sink)
			if fail {
				require.Error(t, err)
				require.NotContains(t, err.Error(), "vertex-key")
				require.Contains(t, err.Error(), "[redacted]")
				for _, event := range sink.events {
					require.NotContains(t, event.Error, "vertex-key")
				}
			} else {
				require.NoError(t, err)
				require.Equal(t, "test_complete", sink.events[len(sink.events)-1].Type)
			}
			require.Equal(t, "vertex-key", transport.request.Header.Get("x-goog-api-key"))
			require.Empty(t, transport.request.Header.Get("Authorization"))
			if project == "" {
				require.Equal(t, "aiplatform.googleapis.com", transport.request.URL.Host)
				require.NotContains(t, transport.request.URL.Path, "/projects/")
			} else {
				require.Equal(t, "us-central1-aiplatform.googleapis.com", transport.request.URL.Host)
				require.Contains(t, transport.request.URL.Path, "/projects/my-project/")
			}
		}
	}
}
