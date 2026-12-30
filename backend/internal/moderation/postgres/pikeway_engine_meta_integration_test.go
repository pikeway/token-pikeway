//go:build integration

package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/moderation"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

// pikeway_engine_meta_integration_test.go verifies migrated PostgreSQL preserves
// independent engine provenance in both summary and detailed review reads.
func TestPikewayEngineMetaPostgresRoundTrip(t *testing.T) {
	db := postgrescontainer.New(t)
	store := NewContentModerationRepository(db, nil)
	log := &moderation.ContentModerationLog{RequestID: "local-typesafe", Mode: "pre_block", Action: "incomplete", Source: "user", CategoryScores: map[string]float64{"sexual": 0.01}, ThresholdSnapshot: map[string]float64{"sexual": 0.65}, AuditComplete: false, ImageUnitCount: 1, FailedUnitCount: 1, FailedUnits: []moderation.ContentModerationFailedUnit{{Type: "image", Error: "TypeSafe is text-only; images were not audited"}}, PikewayEngineMeta: &moderation.PikewayEngineMeta{Engine: "typesafe", Model: "jev-test", RulesVersion: moderation.PikewayTypeSafeRulesVersion, SkippedImages: 1}}
	require.NoError(t, store.CreateLog(t.Context(), log))
	got, err := store.GetLog(t.Context(), log.ID)
	require.NoError(t, err)
	require.Equal(t, log.PikewayEngineMeta, got.PikewayEngineMeta)
	require.False(t, got.AuditComplete)
	require.Empty(t, got.InputItems)
	rows, _, err := store.ListLogs(t.Context(), moderation.ContentModerationLogFilter{})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, log.PikewayEngineMeta, rows[0].PikewayEngineMeta)
}
