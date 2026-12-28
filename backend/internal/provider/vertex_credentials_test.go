package provider

import (
	"testing"

	"github.com/stretchr/testify/require"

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
