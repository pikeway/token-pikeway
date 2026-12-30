package postgres

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/moderation"
)

// pikeway_risk_exceptions_test.go verifies transactional evidence marking and
// all penalty-count predicates, independently of the current administrator list.

func TestPikewayRiskCyberEvidenceTransaction(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "rollback"}[fail], func(t *testing.T) {
			db, mock := newSQLMock(t)
			repo := newTestModerationRepository(db)
			actor := int64(17)
			warning := &moderation.ContentModerationCyberWarning{PikewayRiskEvidence: moderation.PikewayRiskEvidence{RiskLogOnly: true}, UserID: &actor}
			mock.ExpectBegin()
			mock.ExpectQuery(regexp.QuoteMeta("SELECT status FROM users WHERE id = $1 FOR UPDATE")).WithArgs(actor).
				WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(moderation.StatusActive))
			mock.ExpectQuery("INSERT INTO content_moderation_cyber_warnings").
				WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(5, time.Now()))
			mark := mock.ExpectExec("SET risk_log_only = TRUE, violation_count = 0, auto_banned = FALSE, email_sent = FALSE").WithArgs(int64(5))
			if fail {
				mark.WillReturnError(sqlmock.ErrCancelled)
				mock.ExpectRollback()
			} else {
				mark.WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			}
			banned, err := repo.CreateCyberWarningAndApplyUserBan(t.Context(), warning, moderation.ContentModerationCyberWarningPolicy{AutoBanEnabled: true, BanThreshold: 1, WindowHours: 24})
			if fail {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.False(t, banned)
			require.Zero(t, warning.ViolationCount)
			require.False(t, warning.AutoBanned)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestPikewayRiskHistoryAlwaysExcludesExceptions(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newTestModerationRepository(db)
	since := time.Now().Add(-time.Hour)
	mock.ExpectQuery(regexp.QuoteMeta("AND mode <> 'risk_control_log_only'")).WithArgs(int64(17), since).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	count, err := repo.CountFlaggedByUserSince(t.Context(), 17, since)
	require.NoError(t, err)
	require.Zero(t, count)
	mock.ExpectQuery(regexp.QuoteMeta("AND risk_log_only = FALSE")).WithArgs(int64(17), since).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	count, err = repo.CountCyberWarningsByUserSince(t.Context(), 17, since)
	require.NoError(t, err)
	require.Zero(t, count)
	// The transaction count must use the same permanent exclusion.
	mock.ExpectBegin()
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	mock.ExpectQuery(regexp.QuoteMeta("AND risk_log_only = FALSE")).WithArgs(int64(17), sqlmock.AnyArg(), int64(6)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectExec("SET violation_count = ").WithArgs(int64(6), 1, false).WillReturnResult(sqlmock.NewResult(0, 1))
	actor := int64(17)
	warning := &moderation.ContentModerationCyberWarning{ID: 6, UserID: &actor}
	banned, err := repo.applyCyberWarningUserBanTx(t.Context(), tx, warning, moderation.ContentModerationCyberWarningPolicy{AutoBanEnabled: true, BanThreshold: 2, WindowHours: 24}, moderation.StatusActive, true)
	require.NoError(t, err)
	require.False(t, banned)
	require.Equal(t, 1, warning.ViolationCount)
	mock.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}
