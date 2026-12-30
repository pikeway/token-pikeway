package provider

import (
	"context"
	"net/http"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/gemini"
	"github.com/TokenFlux/TokenRouter/internal/upstream/vertex"
)

// pikeway_vertex_credentials.go validates Vertex credentials and selects Express or project endpoints.

// ValidateVertexConfiguration validates the selected Vertex credential and endpoint
// without exchanging tokens or exposing secret credential text in errors.
func ValidateVertexConfiguration(value *provider.Record) error {
	if err := provider.ValidateVertexCredentials(value); err != nil {
		return err
	}
	if value == nil || value.Type != capability.ProviderTypeServiceAccount ||
		(value.Platform != capability.PlatformGemini && value.Platform != capability.PlatformAnthropic) {
		return nil
	}
	if !value.IsVertexAPIKey() {
		if _, err := ParseVertexServiceAccountKey(value); err != nil {
			return apperror.BadRequest("VERTEX_SERVICE_ACCOUNT_INVALID", "invalid Vertex service account credentials")
		}
	}
	if value.Platform == capability.PlatformGemini {
		_, err := BuildVertexGeminiRecordURL(value, "gemini-probe", "generateContent", false)
		return err
	}
	_, err := vertex.BuildVertexAnthropicURL(value.VertexProjectID(vertex.ServiceAccountProjectID), value.VertexLocation(""), "claude-probe", false)
	return err
}

// BuildVertexGeminiRecordURL selects the projectless Express endpoint only for
// Gemini API-key records. Explicit blank projects never fall back to stale SA JSON.
func BuildVertexGeminiRecordURL(value *provider.Record, model, action string, stream bool) (string, error) {
	if err := provider.ValidateVertexCredentials(value); err != nil {
		return "", err
	}
	if value.IsVertexAPIKey() && value.VertexProjectID(vertex.ServiceAccountProjectID) == "" {
		return vertex.BuildVertexGeminiExpressURL(model, action, stream)
	}
	return vertex.BuildVertexGeminiURL(value.VertexProjectID(vertex.ServiceAccountProjectID), value.VertexLocation(model), model, action, stream)
}

// buildPikewayVertexAPIKeyProbe shares request authentication with live forwarding.
func (s *GeminiProviderTest) buildPikewayVertexAPIKeyProbe(ctx context.Context, value *provider.Record, model string, payload []byte) (*http.Request, error) {
	req, _, err := gemini.BuildRequest(ctx, payload, gemini.RequestPlan{
		Mode: gemini.VertexAPIKeyCredential, Model: model, Action: "streamGenerateContent", Native: true, UpstreamStream: true,
		APIKey: func() string { return value.GetCredential("api_key") },
		VertexURL: func(action string, stream bool) (string, error) {
			return BuildVertexGeminiRecordURL(value, model, action, stream)
		},
	})
	if err == nil {
		s.applyUserAgent(req)
	}
	return req, err
}

// buildGeminiServiceAccountRequest dispatches Vertex API keys without a token source.
func (s *GeminiProviderTest) buildGeminiServiceAccountRequest(ctx context.Context, value *provider.Record, model string, payload []byte) (*http.Request, error) {
	if err := provider.ValidateVertexCredentials(value); err != nil {
		return nil, err
	}
	if value.IsVertexAPIKey() {
		return s.buildPikewayVertexAPIKeyProbe(ctx, value, model, payload)
	}
	return s.buildGeminiServiceAccountTokenRequest(ctx, value, model, payload)
}

// pikewayVertexProbeError removes a Vertex key echoed in upstream or transport errors.
func pikewayVertexProbeError(value *provider.Record, message string) string {
	if !value.IsVertexAPIKey() {
		return message
	}
	if key := strings.TrimSpace(value.GetCredential("api_key")); key != "" {
		return strings.ReplaceAll(message, key, "[redacted]")
	}
	return message
}

// pikewayVertexModelDiscovery rejects SA-only discovery for API-key records.
func pikewayVertexModelDiscovery(value *provider.Record) error {
	if value.IsVertexAPIKey() {
		return newUpstreamModelSyncConfigError("Vertex API key model discovery is unavailable; configure model rules manually", nil)
	}
	return nil
}
