package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// pikeway_output_tps_test.go distinguishes measured empty populations from SQL
// failure and timeout, and verifies raw timings with saved platform/group filters.
func TestPikewayOutputTPSNullOnFailure(t *testing.T) {
	start := time.Date(2047, 1, 1, 0, 0, 0, 0, time.UTC)
	filter := &ops.OpsDashboardFilter{StartTime: start, EndTime: start.Add(time.Hour)}
	for _, tc := range []struct {
		name   string
		err    error
		status string
	}{
		{"failed", errors.New("fixture query error"), "query_failed"},
		{"deadline", context.DeadlineExceeded, "timed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := newSQLMock(t)
			mock.ExpectQuery("WITH samples AS MATERIALIZED").WithArgs(start, filter.EndTime).WillReturnError(tc.err)
			result := (&Store{db: db}).pikewayOutputTPS(t.Context(), filter)
			require.Equal(t, tc.status, result.Status)
			require.Nil(t, result.Samples)
			require.Nil(t, result.P5)
			require.Nil(t, result.P10)
			require.Nil(t, result.P50)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
	db, mock := newSQLMock(t)
	mock.ExpectQuery("WITH samples AS MATERIALIZED").WillReturnRows(sqlmock.NewRows([]string{"n", "p5", "p10", "p50"}).AddRow(0, nil, nil, nil))
	result := (&Store{db: db}).pikewayOutputTPS(t.Context(), filter)
	require.Equal(t, "observed", result.Status)
	require.EqualValues(t, 0, *result.Samples)
	require.Nil(t, result.P50)
	require.NoError(t, mock.ExpectationsWereMet())
	group := int64(7)
	filter.GroupID, filter.Platform = &group, " OpenAI "
	query, args := pikewayOutputTPSSQL(filter)
	require.Contains(t, query, "upstream_last_output_ms")
	require.Contains(t, query, "usage_complete")
	require.Contains(t, query, "ul.group_id = $3")
	require.Contains(t, query, "ul.platform = $4")
	require.NotContains(t, query, "duration_ms")
	require.NotContains(t, query, "ops_metrics_hourly")
	require.Equal(t, []any{start, filter.EndTime, group, "openai"}, args)
}
