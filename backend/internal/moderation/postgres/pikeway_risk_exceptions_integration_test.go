//go:build integration

package postgres

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	identitypg "github.com/TokenFlux/TokenRouter/internal/identity/postgres"
	"github.com/TokenFlux/TokenRouter/internal/moderation"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

// pikeway_risk_exceptions_integration_test.go verifies migrated PostgreSQL never
// counts retained exception evidence when ordinary or Cyber penalties resume.

func TestPikewayRiskEvidenceNeverBecomesPenalty(t *testing.T) {
	db := postgrescontainer.New(t)
	store := NewContentModerationRepository(db, func(tx *sql.Tx) UserStatusTx { return identitypg.NewRiskStatusParticipant(tx) })
	var userID int64
	err := db.QueryRowContext(t.Context(), `INSERT INTO users (email, password_hash, role, status)
VALUES ('risk-exception@example.test', 'fixture', 'user', 'active') RETURNING id`).Scan(&userID)
	require.NoError(t, err)
	since := time.Now().Add(-time.Hour)
	ordinary := &moderation.ContentModerationLog{UserID: &userID, Mode: moderation.PikewayRiskLogOnly, Action: moderation.ContentModerationActionKeywordBlock, Flagged: true}
	require.NoError(t, store.CreateLog(t.Context(), ordinary))
	count, err := store.CountFlaggedByUserSince(t.Context(), userID, since)
	require.NoError(t, err)
	require.Zero(t, count)
	policy := moderation.ContentModerationCyberWarningPolicy{AutoBanEnabled: true, BanThreshold: 2, WindowHours: 24}
	warning := &moderation.ContentModerationCyberWarning{UserID: &userID, WarningText: "upstream refusal", PikewayRiskEvidence: moderation.PikewayRiskEvidence{RiskLogOnly: true}}
	banned, err := store.CreateCyberWarningAndApplyUserBan(t.Context(), warning, policy)
	require.NoError(t, err)
	require.False(t, banned)
	require.Zero(t, warning.ViolationCount)
	got, err := store.GetCyberWarning(t.Context(), warning.ID)
	require.NoError(t, err)
	require.True(t, got.RiskLogOnly)
	require.Equal(t, "upstream refusal", got.WarningText)
	rows, _, err := store.ListCyberWarnings(t.Context(), moderation.ContentModerationCyberWarningFilter{})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.True(t, rows[0].RiskLogOnly)
	count, err = store.CountCyberWarningsByUserSince(t.Context(), userID, since)
	require.NoError(t, err)
	require.Zero(t, count)
	// The administrator list is not read by persistence: subsequent normal events
	// count only normal history, even after exceptions have been removed.
	for index := 1; index <= 2; index++ {
		next := &moderation.ContentModerationCyberWarning{UserID: &userID, WarningText: "later refusal"}
		banned, err = store.CreateCyberWarningAndApplyUserBan(t.Context(), next, policy)
		require.NoError(t, err)
		require.Equal(t, index, next.ViolationCount)
		require.Equal(t, index == 2, banned)
	}
}
