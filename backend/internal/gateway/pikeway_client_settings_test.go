package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	settingscore "github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_client_settings_test.go verifies raw header validation before settings preparation.

func TestPikewayCodexSettingsRejectControlBytes(t *testing.T) {
	rules := AdminSettingsRules{
		NormalizeUserAgentVersion:  func(v string) string { return v },
		ValidateClaudePromptBlocks: func(string) error { return nil },
	}
	participant := AdminSettingsParticipant(rules)
	stored := map[string]string{SettingKeyOpenAICodexUserAgent: "client/1.2.3"}
	for _, raw := range []string{"\nclient/1.2.3", "client/1.2.3\r", "client/1.2.3\r\nX-Test: value", "\vclient/1.2.3", "client/1.2.3\x00", "client/1.2.3\x7f"} {
		t.Run(strings.ReplaceAll(raw, "/", "_"), func(t *testing.T) {
			encoded, err := json.Marshal(raw)
			require.NoError(t, err)
			change, err := participant.Prepare(context.Background(), settingscore.Fields{SettingKeyOpenAICodexUserAgent: encoded}, stored)
			require.ErrorContains(t, err, "control characters")
			require.Empty(t, change.Values)
			require.Equal(t, "client/1.2.3", stored[SettingKeyOpenAICodexUserAgent])
		})
	}
	for _, raw := range []string{" \tclient/1.2.3\t ", ""} {
		encoded, err := json.Marshal(raw)
		require.NoError(t, err)
		change, err := participant.Prepare(context.Background(), settingscore.Fields{SettingKeyOpenAICodexUserAgent: encoded}, stored)
		require.NoError(t, err)
		require.Equal(t, map[string]string{SettingKeyOpenAICodexUserAgent: strings.TrimSpace(raw)}, change.Values)
	}
	change, err := participant.Prepare(context.Background(), settingscore.Fields{SettingKeyOpenAIAllowClaudeCodeCodexPlugin: json.RawMessage(`false`)}, stored)
	require.NoError(t, err)
	require.NotContains(t, change.Values, SettingKeyOpenAICodexUserAgent)
}
