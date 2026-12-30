package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_gateway_test.go checks YAML loading, historical defaults, and explicit disabled values.

func TestPikewayGatewayCompatibilityConfig(t *testing.T) {
	cfg, err := newConfigFixture(t).Load()
	require.NoError(t, err)
	require.Equal(t, 128, cfg.Gateway.Pikeway.MinOutputTokens)
	require.False(t, cfg.Gateway.Pikeway.DisableOpenAITransportErrorCooldown)
	require.False(t, cfg.Gateway.Pikeway.AntigravityGeminiOmitIncludeThoughts)
	fixture := newConfigFixture(t)
	for path, value := range map[string]any{
		"config_version":                    4,
		"auth.jwt.secret":                   "pikeway-test-secret-longer-than-thirty-two",
		"gateway.pikeway.min_output_tokens": 0,
		"gateway.pikeway.disable_openai_transport_error_cooldown":  true,
		"gateway.pikeway.antigravity_gemini_omit_include_thoughts": true,
		"gateway.streaming.wait_ping_interval_seconds":             0,
	} {
		require.NoError(t, setConfigPath(fixture.document.Content[0], path, configValueNode(value)))
	}
	cfg, err = fixture.Load()
	require.NoError(t, err)
	require.Zero(t, cfg.Gateway.Pikeway.MinOutputTokens)
	require.Zero(t, cfg.Gateway.Streaming.WaitPingIntervalSeconds)
	require.True(t, cfg.Gateway.Pikeway.DisableOpenAITransportErrorCooldown)
	require.True(t, cfg.Gateway.Pikeway.AntigravityGeminiOmitIncludeThoughts)
	for _, interval := range []int{-1, 1, 4, 31} {
		cfg.Gateway.Streaming.WaitPingIntervalSeconds = interval
		require.ErrorContains(t, cfg.Validate(), "wait_ping_interval_seconds")
	}
	for _, interval := range []int{0, 5, 10, 30} {
		cfg.Gateway.Streaming.WaitPingIntervalSeconds = interval
		require.NoError(t, cfg.Validate())
	}
	cfg.Gateway.Pikeway.MinOutputTokens = -1
	require.ErrorContains(t, cfg.Validate(), "gateway.pikeway.min_output_tokens")
}
