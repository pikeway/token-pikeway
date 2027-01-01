package provider

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestVertexMultiRegionLocation checks the location and the price factor of a
// provider on the eu multi-region. A per-model override still wins, and Claude on
// Vertex keeps the configured location.
func TestVertexMultiRegionLocation(t *testing.T) {
	value := &Record{Platform: capability.PlatformGemini, Type: capability.ProviderTypeServiceAccount, Credentials: map[string]any{
		"location": "eu", "vertex_model_locations": map[string]any{"gemini-3.6-flash": "europe-west4"},
	}}
	for _, tc := range []struct {
		model, location string
		factor          float64
	}{
		{"gemini-3.7-flash", "eu", 1.1},
		{"gemini-3.6-flash", "europe-west4", 1},
		{"gemini-2.5-pro", "global", 1},
		{"", "eu", 1},
	} {
		require.Equal(t, tc.location, value.VertexLocation(tc.model), tc.model)
		require.Equal(t, tc.factor, value.UpstreamPriceFactor(tc.model), tc.model)
	}
	value.Platform = capability.PlatformAnthropic
	require.Equal(t, "eu", value.VertexLocation("claude-opus-4-6"))
	require.Equal(t, 1.0, value.UpstreamPriceFactor("claude-opus-4-6"))
}

// TestGoogleGenerationSurface checks which providers Google bills per token.
// Relays, the subscription endpoints, and other vendors have no surface.
func TestGoogleGenerationSurface(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record *Record
		want   google.GenerationSurface
	}{
		{"missing", nil, ""},
		{"API key", &Record{Platform: capability.PlatformGemini, Type: capability.ProviderTypeAPIKey}, google.GeminiAPISurface},
		{"API key at a relay", &Record{Platform: capability.PlatformGemini, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example.com"}}, ""},
		{"Vertex", &Record{Platform: capability.PlatformGemini, Type: capability.ProviderTypeServiceAccount, Credentials: map[string]any{"location": "global"}}, google.VertexSurface},
		{"AI Studio OAuth", &Record{Platform: capability.PlatformGemini, Type: capability.ProviderTypeOAuth}, google.GeminiAPISurface},
		{"Code Assist OAuth", &Record{Platform: capability.PlatformGemini, Type: capability.ProviderTypeOAuth, Credentials: map[string]any{"project_id": "p"}}, ""},
		{"Antigravity", &Record{Platform: capability.PlatformAntigravity, Type: capability.ProviderTypeOAuth}, ""},
		{"OpenAI-compatible Google endpoint", &Record{Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{"base_url": "https://generativelanguage.googleapis.com/v1beta/openai"}}, google.GeminiAPISurface},
		{"OpenAI", &Record{Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey}, ""},
	} {
		require.Equal(t, tc.want, tc.record.GoogleGenerationSurface(), tc.name)
	}
}
