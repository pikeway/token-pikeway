//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/ops"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

// pikeway_alert_silence_scenario_integration_test.go covers ops_repo_alerts.go and verifies empty-platform scopes on the repaired schema.

func TestPikewayBlankPlatformSilencePostgres(t *testing.T) {
	db := postgrescontainer.New(t)
	store := NewOpsRepository(db)
	rule, err := store.CreateAlertRule(t.Context(), &ops.OpsAlertRule{Name: "fixture silence", Enabled: true, Severity: "P2", MetricType: "error_rate", Operator: ">", Threshold: 1, WindowMinutes: 1, SustainedMinutes: 1, CooldownMinutes: 1})
	require.NoError(t, err)
	now := time.Now().UTC()
	until := now.Add(time.Hour)
	entry, err := store.CreateAlertSilence(t.Context(), &ops.OpsAlertSilence{RuleID: rule.ID, Until: until})
	require.NoError(t, err)
	require.Empty(t, entry.Platform)
	ok, err := store.IsAlertSilenced(t.Context(), rule.ID, "", nil, nil, now)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = store.IsAlertSilenced(t.Context(), rule.ID, "openai", nil, nil, now)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = store.IsAlertSilenced(t.Context(), rule.ID, "", nil, nil, until.Add(time.Second))
	require.NoError(t, err)
	require.False(t, ok)
}
