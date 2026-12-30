package provider

import (
	"context"
	"errors"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_vertex_credentials.go selects and validates Gemini Vertex API-key authentication.

// IsVertexAPIKey identifies Gemini Vertex credentials that bypass token exchange.
func (r *Record) IsVertexAPIKey() bool {
	return r != nil && r.Platform == capability.PlatformGemini && r.Type == capability.ProviderTypeServiceAccount &&
		strings.TrimSpace(r.GetCredential("auth_mode")) == "apikey"
}

// ValidateVertexCredentials rejects unsupported Vertex authentication modes and
// empty API keys. Service-account JSON is validated by the credential adapter.
// @project-doc docs/interfaces/gemini_upstream.md#vertex_service_account_execution
func ValidateVertexCredentials(r *Record) error {
	if r == nil || r.Type != capability.ProviderTypeServiceAccount ||
		(r.Platform != capability.PlatformGemini && r.Platform != capability.PlatformAnthropic) {
		return nil
	}
	if raw, exists := r.Credentials["auth_mode"]; exists {
		if _, ok := raw.(string); !ok {
			return apperror.BadRequest("VERTEX_AUTH_MODE_INVALID", "Vertex auth_mode must be a string")
		}
	}
	mode := strings.TrimSpace(r.GetCredential("auth_mode"))
	switch mode {
	case "", "service_account":
		return nil
	case "apikey":
		if !r.IsVertexAPIKey() {
			return apperror.BadRequest("VERTEX_AUTH_MODE_INVALID", "Anthropic Vertex requires service account credentials")
		}
		key, ok := r.Credentials["api_key"].(string)
		if !ok || strings.TrimSpace(key) == "" {
			return apperror.BadRequest("VERTEX_API_KEY_REQUIRED", "vertex api_key not configured")
		}
		return nil
	default:
		return apperror.BadRequest("VERTEX_AUTH_MODE_INVALID", "unsupported Vertex auth_mode")
	}
}

// pikewayVertexAccessToken keeps API-key credentials outside the token cache.
func pikewayVertexAccessToken(ctx context.Context, value *Record, exchange func(context.Context, *Record) (string, error)) (string, error) {
	if err := ValidateVertexCredentials(value); err != nil {
		return "", err
	}
	if value.IsVertexAPIKey() {
		return "", errors.New("Vertex API key credentials do not use access tokens")
	}
	if exchange == nil {
		return "", errors.New("Vertex token provider not configured")
	}
	return exchange(ctx, value)
}

// isPikewayVertexExpress distinguishes the projectless endpoint for price selection.
func (r *Record) isPikewayVertexExpress() bool {
	return r.IsVertexAPIKey() && strings.TrimSpace(r.GetCredential("project_id")) == ""
}
