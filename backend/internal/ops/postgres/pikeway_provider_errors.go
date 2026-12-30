package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/lib/pq"

	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// pikeway_provider_errors.go counts independent recorded upstream attempts.
// This intentionally excludes final request rows, legacy summaries and token
// probes; retry recovery, wire HTTP 200 and business exclusion do not erase an
// actual retained upstream failure. Empty groups become zero only after success.

func (r *Store) PikewayProviderErrorCounts(ctx context.Context, ids []int64, start, end time.Time, zone string) ([]ops.PikewayProviderErrorCount, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("nil ops repository")
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT provider_id, to_char(created_at AT TIME ZONE $4, 'YYYY-MM-DD'), COUNT(*)::bigint
FROM ops_upstream_attempts
WHERE created_at >= $1 AND created_at < $2
  AND provider_id = ANY($3) AND NOT is_count_tokens
  AND error_phase IN ('upstream', 'provider_auth', 'account_auth')
GROUP BY provider_id, to_char(created_at AT TIME ZONE $4, 'YYYY-MM-DD')
ORDER BY provider_id, to_char(created_at AT TIME ZONE $4, 'YYYY-MM-DD')`, start, end, pq.Array(ids), zone)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ops.PikewayProviderErrorCount{}
	for rows.Next() {
		var row ops.PikewayProviderErrorCount
		if err := rows.Scan(&row.ProviderID, &row.Date, &row.Count); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
