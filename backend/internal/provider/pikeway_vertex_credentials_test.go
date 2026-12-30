package provider

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestBuildProviderForCreateVertexAPIKey rejects empty keys and Anthropic API-key mode.
func TestBuildProviderForCreateVertexAPIKey(t *testing.T) {
	for _, platform := range []string{capability.PlatformGemini, capability.PlatformAnthropic} {
		for _, key := range []any{"", "  ", nil, 42, true, "vertex-secret"} {
			value, err := BuildProviderForCreate(&CreateProviderInput{
				Platform: platform, Type: capability.ProviderTypeServiceAccount,
				Credentials: map[string]any{"auth_mode": "apikey", "api_key": key},
			}, nil,
				CreationOptions{Now: time.Now, LoadLocation: time.LoadLocation})
			if platform == capability.PlatformGemini && key == "vertex-secret" {
				require.NoError(t, err)
				require.True(t, value.IsVertexAPIKey())
			} else {
				require.Error(t, err)
			}
		}
	}
}

// TestConfigurationVertexAPIKey preserves the latest omitted key, rotates explicit
// keys and rejects clearing a required key at the locked configuration boundary.
func TestConfigurationVertexAPIKey(t *testing.T) {
	for _, mode := range []string{"omit", "rotate", "empty", "null", "anthropic"} {
		t.Run(mode, func(t *testing.T) {
			current := &Record{Platform: capability.PlatformGemini, Type: capability.ProviderTypeServiceAccount, Credentials: map[string]any{"auth_mode": "apikey", "api_key": "latest-key"}}
			input := map[string]any{"auth_mode": "apikey", "project_id": ""}
			expected := "latest-key"
			switch mode {
			case "rotate":
				expected = "new-key"
				input["api_key"] = expected
			case "empty":
				input["api_key"] = " "
			case "null":
				input["api_key"] = nil
			}
			desired := CloneRecord(current)
			desired.Credentials = input
			if mode == "anthropic" {
				current = CloneRecord(current)
				current.Platform = capability.PlatformAnthropic
			}
			out, err := ApplyConfigurationChange(current, desired, ConfigurationChange{Fields: ConfigCredentials, PreserveSensitive: true, CredentialInput: input})
			if mode == "empty" || mode == "null" || mode == "anthropic" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, expected, out.GetCredential("api_key"))
			require.Empty(t, out.GetCredential("project_id"))
		})
	}
}
