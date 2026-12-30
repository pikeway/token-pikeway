//go:build integration

package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// pikeway_output_tps_integration_test.go verifies exact raw percentiles with
// uneven hour populations and excludes incomplete, missing and system timings.
func TestPikewayOutputTPSRawPopulation(t *testing.T) {
	ctx := t.Context()
	start := time.Date(2047, 7, 11, 0, 0, 0, 0, time.UTC)
	end := start.Add(3 * time.Hour)
	var userID, keyID, providerID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO users(email,password_hash) VALUES('pikeway-tps@test.local','fixture') RETURNING id`).Scan(&userID))
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name) VALUES($1,'sk-pikeway-tps','fixture') RETURNING id`, userID).Scan(&keyID))
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO providers(name,platform,type) VALUES('pikeway-tps','openai','apikey') RETURNING id`).Scan(&providerID))
	t.Cleanup(func() {
		cleanup := context.Background()
		for _, statement := range []struct {
			query string
			id    int64
		}{
			{`DELETE FROM usage_logs WHERE provider_id=$1`, providerID},
			{`DELETE FROM api_keys WHERE id=$1`, keyID},
			{`DELETE FROM providers WHERE id=$1`, providerID},
			{`DELETE FROM users WHERE id=$1`, userID},
		} {
			_, err := integrationDB.ExecContext(cleanup, statement.query, statement.id)
			require.NoError(t, err)
		}
	})
	complete := `{"upstream_stream":true,"upstream_complete":true,"usage_complete":true,"values":{"upstream_started_ms":100,"upstream_last_output_ms":1100}}`
	insert := func(name string, tokens int, timings any, at time.Time, platform string) {
		_, err := integrationDB.ExecContext(ctx, `INSERT INTO usage_logs(user_id,billing_user_id,api_key_id,provider_id,request_id,platform,model,output_tokens,duration_ms,timings,created_at)
 VALUES($1,$1,$2,$3,$4,$5,'fixture',$6,999999,$7::jsonb,$8)`, userID, keyID, providerID, name, platform, tokens, timings, at)
		require.NoError(t, err)
	}
	// One slow first hour and nineteen samples in the second: mean hourly
	// percentiles differ sharply from exact percentiles of all twenty requests.
	for i := 1; i <= 20; i++ {
		at := start.Add(time.Minute)
		if i > 1 {
			at = start.Add(time.Hour + time.Duration(i)*time.Minute)
		}
		insert(fmt.Sprintf("pikeway-tps-%d", i), i*10, complete, at, "openai")
	}
	for i, raw := range []any{
		nil,
		`{"upstream_stream":false,"upstream_complete":true,"usage_complete":true,"values":{"upstream_started_ms":100,"upstream_last_output_ms":1100}}`,
		`{"upstream_stream":true,"upstream_complete":false,"usage_complete":true,"values":{"upstream_started_ms":100,"upstream_last_output_ms":1100}}`,
		`{"upstream_stream":true,"upstream_complete":true,"usage_complete":false,"values":{"upstream_started_ms":100,"upstream_last_output_ms":1100}}`,
		`{"upstream_stream":true,"upstream_complete":true,"usage_complete":true,"values":{"upstream_started_ms":100,"upstream_last_output_ms":100}}`,
		`{"upstream_stream":true,"upstream_complete":true,"usage_complete":true,"values":{"upstream_started_ms":100,"upstream_last_output_ms":99}}`,
		`{"upstream_stream":true,"upstream_complete":true,"usage_complete":true,"values":{"upstream_started_ms":100}}`,
	} {
		insert(fmt.Sprintf("pikeway-tps-invalid-%d", i), 99999, raw, start.Add(2*time.Minute), "openai")
	}
	insert("pikeway-tps-zero", 0, complete, start.Add(time.Minute), "openai")
	insert("pikeway-tps-negative", -1, complete, start.Add(time.Minute), "openai")
	insert("pikeway-tps-end", 99999, complete, end, "openai")
	insert("pikeway-tps-other-platform", 99999, complete, start.Add(time.Minute), "anthropic")
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO usage_logs(provider_id,request_id,request_source,system_usage,platform,model,output_tokens,timings,created_at)
 VALUES($1,'pikeway-tps-system','group_probe','{"parent_request_id":"pikeway-tps-parent"}','openai','fixture',99999,$2::jsonb,$3)`, providerID, complete, start.Add(time.Minute))
	require.NoError(t, err)
	repo := NewOpsRepository(integrationDB)
	filter := &ops.OpsDashboardFilter{StartTime: start, EndTime: end, Platform: "openai", QueryMode: ops.OpsQueryModeAuto}
	out, err := repo.pikewayQueryOutputTPS(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, "observed", out.Status)
	require.EqualValues(t, 20, *out.Samples)
	require.InDelta(t, 19.5, *out.P5, 0.00001)
	require.InDelta(t, 29, *out.P10, 0.00001)
	require.InDelta(t, 105, *out.P50, 0.00001)
	// The public overview assembly reads the same raw population even when its
	// supplied counts represent preaggregated data.
	overview, err := repo.dashboardOverview(ctx, filter, opsDashboardPartial{successCount: 20})
	require.NoError(t, err)
	require.Equal(t, out, overview.OutputTPS)
	empty, err := repo.pikewayQueryOutputTPS(ctx, &ops.OpsDashboardFilter{StartTime: end, EndTime: end})
	require.NoError(t, err)
	require.EqualValues(t, 0, *empty.Samples)
	require.Nil(t, empty.P5)
	require.Nil(t, empty.P10)
	require.Nil(t, empty.P50)
}
