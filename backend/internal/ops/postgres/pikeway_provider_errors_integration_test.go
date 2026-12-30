//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// pikeway_provider_errors_integration_test.go exercises the real attempts table
// across a DST calendar, error-only dates, recovered retries and excluded probes.
func TestPikewayProviderErrorCountsCalendarAndAttempts(t *testing.T) {
	ctx := t.Context()
	loc, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	start := time.Date(2046, 3, 10, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 3)
	var providerID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO providers(name,platform,type) VALUES('pikeway-error-attempt-fixture','openai','apikey') RETURNING id`).Scan(&providerID))
	t.Cleanup(func() {
		cleanup := context.Background()
		_, err := integrationDB.ExecContext(cleanup, `DELETE FROM ops_upstream_attempts WHERE provider_id=$1`, providerID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(cleanup, `DELETE FROM ops_error_logs WHERE provider_id=$1`, providerID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(cleanup, `DELETE FROM providers WHERE id=$1`, providerID)
		require.NoError(t, err)
	})
	repo := NewOpsRepository(integrationDB)
	for i, tc := range []struct {
		at       time.Time
		phase    string
		status   int
		upstream int
		event    int
		probe    bool
		business bool
		recovery string
	}{
		{start, "upstream", 200, 429, 0, false, false, "retry"},
		{start.Add(time.Hour), "upstream", 200, 200, 503, false, false, "switch"},
		{start.AddDate(0, 0, 1).Add(time.Hour), "provider_auth", 502, 0, 0, false, true, ""},
		{start.AddDate(0, 0, 2).Add(time.Hour), "upstream", 500, 500, 0, true, false, ""},
		{start.AddDate(0, 0, 2).Add(2 * time.Hour), "request", 400, 0, 0, false, false, ""},
		{end, "upstream", 500, 500, 0, false, false, ""},
		{start.Add(-time.Millisecond), "upstream", 500, 500, 0, false, false, ""},
	} {
		upstream := tc.upstream
		_, err := repo.InsertErrorLog(ctx, &ops.OpsInsertErrorLogInput{
			ProviderID: &providerID, RequestID: "pikeway-error-attempt", AttemptNumber: i + 1,
			CreatedAt: tc.at, ErrorPhase: tc.phase, ErrorType: "fixture", Severity: "P2",
			ErrorOwner: "provider", StatusCode: tc.status, UpstreamStatusCode: &upstream,
			UpstreamEventStatusCode: tc.event, IsCountTokens: tc.probe, IsBusinessLimited: tc.business,
			RecoveryAction: tc.recovery,
		})
		require.NoError(t, err)
	}
	// Final request errors and legacy no-attempt summaries do not become attempts.
	_, err = repo.InsertErrorLog(ctx, &ops.OpsInsertErrorLogInput{ProviderID: &providerID, CreatedAt: start, ErrorPhase: "upstream", ErrorType: "fixture", Severity: "P2", StatusCode: 503})
	require.NoError(t, err)
	rows, err := repo.PikewayProviderErrorCounts(ctx, []int64{providerID}, start, end, loc.String())
	require.NoError(t, err)
	require.Equal(t, []ops.PikewayProviderErrorCount{
		{ProviderID: providerID, Date: start.Format("2006-01-02"), Count: 2},
		{ProviderID: providerID, Date: start.AddDate(0, 0, 1).Format("2006-01-02"), Count: 1},
	}, rows)
	empty, err := repo.PikewayProviderErrorCounts(ctx, []int64{providerID}, end, end, loc.String())
	require.NoError(t, err)
	require.Empty(t, empty)
	_, err = repo.PikewayProviderErrorCounts(ctx, []int64{providerID}, start, end, "invalid/timezone")
	require.Error(t, err)
}
