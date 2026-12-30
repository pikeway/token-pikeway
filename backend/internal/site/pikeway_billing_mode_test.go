package site

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_billing_mode_test.go verifies opt-out subscription defaults and partial writes.

func TestSettingsParticipantSubscriptionPresence(t *testing.T) {
	registry, err := settings.NewRegistry(SettingsParticipant())
	require.NoError(t, err)
	for _, current := range []string{"", "true", "false"} {
		t.Run("current="+current, func(t *testing.T) {
			stored := map[string]string{SettingKeySubscriptionEnabled: current}
			require.Equal(t, current != "false", ReadAdminSettings(stored).SubscriptionEnabled)
			changes, err := registry.Prepare(context.Background(), settings.Fields{SettingKeyDocURL: json.RawMessage(`"https://example.com"`)}, stored)
			require.NoError(t, err)
			require.Len(t, changes, 1)
			require.NotContains(t, changes[0].Values, SettingKeySubscriptionEnabled)
			for _, enabled := range []string{"true", "false"} {
				changes, err = registry.Prepare(context.Background(), settings.Fields{SettingKeySubscriptionEnabled: json.RawMessage(enabled)}, stored)
				require.NoError(t, err)
				require.Len(t, changes, 1)
				require.Equal(t, map[string]string{SettingKeySubscriptionEnabled: enabled}, changes[0].Values)
			}
		})
	}
}
