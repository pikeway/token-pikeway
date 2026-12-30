package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_vertex_scenario_test.go covers provider_mapper.go and credentials.go.

// TestProviderFromRecordVertexAPIKey keeps auth mode visible and redacts its key.
func TestProviderFromRecordVertexAPIKey(t *testing.T) {
	value := &provider.Record{
		Platform: capability.PlatformGemini, Type: capability.ProviderTypeServiceAccount,
		Credentials: map[string]any{"auth_mode": "apikey", "api_key": "vertex-private-secret", "project_id": ""},
	}
	out := ProviderFromRecordShallow(value)
	require.Equal(t, "apikey", out.Credentials["auth_mode"])
	require.True(t, out.CredentialsStatus["has_api_key"])
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "vertex-private-secret")
	require.Equal(t, "vertex-private-secret", value.GetCredential("api_key"))
}
