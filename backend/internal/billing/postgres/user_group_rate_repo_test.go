package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing"
)

// TestSyncGroupRateMultipliersIsAtomic lets the final insert fail. The clearing
// before it is rolled back and no cache is invalidated.
func TestSyncGroupRateMultipliersIsAtomic(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store := NewUserGroupRateRepository(db)
	store.OnRateInvalidated(func(int64, int64) { t.Error("rates did not change") })
	failure := errors.New("insert failed")

	mock.ExpectBegin()
	mock.ExpectExec("UPDATE user_group_rate_multipliers").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("DELETE FROM user_group_rate_multipliers").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO user_group_rate_multipliers").WillReturnError(failure)
	mock.ExpectRollback()

	err = store.SyncGroupRateMultipliers(context.Background(), 7, []billing.GroupRateMultiplierInput{{UserID: 1, RateMultiplier: 2}})
	require.ErrorIs(t, err, failure)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestSyncGroupRPMOverridesKeepsLastEntryPerUser repeats one user, first with a
// cleared value. Only the last value is written.
func TestSyncGroupRPMOverridesKeepsLastEntryPerUser(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	limit := 30

	mock.ExpectBegin()
	mock.ExpectExec("UPDATE user_group_rate_multipliers").WithArgs(int64(7), pq.Array([]int64{1})).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("DELETE FROM user_group_rate_multipliers").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO user_group_rate_multipliers").
		WithArgs(int64(7), sqlmock.AnyArg(), pq.Array([]int64{1}), pq.Array([]int32{30})).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err = NewUserGroupRateRepository(db).SyncGroupRPMOverrides(context.Background(), 7,
		[]billing.GroupRPMOverrideInput{{UserID: 1}, {UserID: 1, RPMOverride: &limit}})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
