package httpapi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_billing_mode_test.go checks partial updates through composite_update.go.

// TestUpdateSettingsSubscriptionPresence checks preparation before unrelated persistence fails.
func TestUpdateSettingsSubscriptionPresence(t *testing.T) {
	for _, row := range []struct {
		name    string
		payload map[string]any
		want    bool
	}{
		{"omitted", map[string]any{}, true},
		{"null", map[string]any{"subscription_enabled": nil}, true},
		{"disabled", map[string]any{"subscription_enabled": false}, false},
		{"enabled", map[string]any{"subscription_enabled": true}, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, source := runNavigationSettingsUpdate(t, row.payload)
			require.NotNil(t, source.prepared)
			require.Equal(t, row.want, source.prepared.SubscriptionEnabled)
		})
	}
}
