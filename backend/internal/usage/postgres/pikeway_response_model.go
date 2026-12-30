package postgres

import (
	"context"
	"database/sql"

	"github.com/TokenFlux/TokenRouter/internal/usage"
)

// pikeway_response_model.go loads current disclosure policy for usage details.
// Lists already hydrate all groups in one batch and need no extra queries.

// pikewayLoadResponseModelGroup closes raw rows before reusing a transaction's
// connection. Missing or soft-deleted groups keep disclosure disabled.
func (r *Store) pikewayLoadResponseModelGroup(ctx context.Context, rows *sql.Rows, log *usage.UsageLog) (*usage.UsageLog, error) {
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if log.GroupID == nil {
		return log, nil
	}
	groups, err := r.loadGroups(ctx, []int64{*log.GroupID})
	if err != nil {
		return nil, err
	}
	log.Group = groups[*log.GroupID]
	return log, nil
}
