package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// pikeway_output_tps.go queries exact request-level percentiles from raw usage
// timings even when other overview metrics come from hourly aggregates. The
// independent two-second budget leaves measurements null on failure.

// @project-doc docs/operations/ops_monitoring_and_alerting.md#request_output_tps
func (r *Store) pikewayOutputTPS(ctx context.Context, filter *ops.OpsDashboardFilter) *ops.PikewayOutputTPS {
	out, err := r.pikewayQueryOutputTPS(ctx, filter)
	if err == nil {
		return out
	}
	return &ops.PikewayOutputTPS{Status: "query_failed"}
}

func (r *Store) pikewayQueryOutputTPS(ctx context.Context, filter *ops.OpsDashboardFilter) (*ops.PikewayOutputTPS, error) {
	if r == nil || r.db == nil || filter == nil {
		return nil, fmt.Errorf("missing output TPS repository/filter")
	}
	queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	query, args := pikewayOutputTPSSQL(filter)
	var count int64
	var p5, p10, p50 sql.NullFloat64
	err := r.db.QueryRowContext(queryCtx, query, args...).Scan(&count, &p5, &p10, &p50)
	if err != nil {
		if queryCtx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) || isQueryTimeoutErr(err) {
			return &ops.PikewayOutputTPS{Status: "timed_out"}, nil
		}
		return nil, err
	}
	out := &ops.PikewayOutputTPS{Status: "observed", Samples: &count}
	if p5.Valid {
		out.P5 = &p5.Float64
	}
	if p10.Valid {
		out.P10 = &p10.Float64
	}
	if p50.Valid {
		out.P50 = &p50.Float64
	}
	return out, nil
}

func pikewayOutputTPSSQL(filter *ops.OpsDashboardFilter) (string, []any) {
	join, where, args, _ := buildUsageWhere(filter, filter.StartTime.UTC(), filter.EndTime.UTC(), 1)
	return `WITH samples AS MATERIALIZED (
 SELECT ` + usageTPSSQL("ul") + `::float8 AS tps
 FROM usage_logs ul ` + join + ` ` + where + `
 AND ul.request_source = 'user' AND ul.user_id IS NOT NULL
)
SELECT COUNT(tps)::bigint,
 percentile_cont(0.05) WITHIN GROUP (ORDER BY tps),
 percentile_cont(0.10) WITHIN GROUP (ORDER BY tps),
 percentile_cont(0.50) WITHIN GROUP (ORDER BY tps)
FROM samples`, args
}
