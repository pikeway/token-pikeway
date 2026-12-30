package provider_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_vertex_scenario_test.go covers admin_edit.go, credential merging and
// provider credential hooks using the production administration entry point.

func TestPikewayVertexAPIKeyAdminEdit(t *testing.T) {
	for _, mode := range []string{"keep", "rotate", "empty", "anthropic"} {
		t.Run(mode, func(t *testing.T) {
			platform := capability.PlatformGemini
			if mode == "anthropic" {
				platform = capability.PlatformAnthropic
			}
			repo := &updateProviderCredsRepoStub{provider: &providercore.Record{
				ID: 811, Platform: platform, Type: capability.ProviderTypeServiceAccount,
				Credentials: map[string]any{"auth_mode": "apikey", "api_key": "saved-key", "project_id": "old-project", "location": "us-central1"},
			}}
			input := map[string]any{"auth_mode": "apikey", "project_id": "", "location": "us-central1"}
			if mode == "rotate" {
				input["api_key"] = "new-key"
			}
			if mode == "empty" {
				input["api_key"] = "  "
			}
			out, err := newProviderEditorForTest(repo).UpdateProvider(t.Context(), 811, &providercore.UpdateProviderInput{Credentials: input})
			if mode == "empty" || mode == "anthropic" {
				require.Error(t, err)
				require.Zero(t, repo.updateCalls)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, repo.updateCalls)
			expected := "saved-key"
			if mode == "rotate" {
				expected = "new-key"
			}
			require.Equal(t, expected, out.GetCredential("api_key"))
			require.Empty(t, out.GetCredential("project_id"))
		})
	}
}
