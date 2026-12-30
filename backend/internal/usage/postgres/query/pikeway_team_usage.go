package query

import (
	"context"
	"fmt"

	"github.com/TokenFlux/TokenRouter/internal/team"
)

// pikeway_team_usage.go reads team history with optional final-model disclosure
// in the same SQL query, preserving the existing authorized scope and pagination.

// pikewayListUsageLogs applies current group disclosure in SQL and never returns
// intermediate routing or provider-cost evidence to team users.
func pikewayListUsageLogs(ctx context.Context, db TeamExecutor, teamID int64, query team.TeamUsageQuery) ([]team.TeamUsageLogItem, int64, error) {
	where, args := TeamUsageWhere(teamID, query)
	var total int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_logs ul WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limitPos := len(args) + 1
	offsetPos := len(args) + 2
	args = append(args, query.Limit, query.Offset)
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT ul.id, ul.user_id, COALESCE(u.email, ''), ul.api_key_id, COALESCE(k.name, ''),
		       ul.request_id, CASE WHEN TRIM(COALESCE(ul.requested_model, '')) = '' THEN ul.model ELSE ul.requested_model END, ul.actual_cost,
		       ul.input_tokens, ul.output_tokens, ul.created_at,
		       CASE WHEN g.routing_policy->'enabled' = 'true'::jsonb
		             AND g.routing_policy->'features_config'->'expose_response_model' = 'true'::jsonb
		            THEN NULLIF(COALESCE(NULLIF(TRIM(ul.upstream_response_model), ''),
		                                NULLIF(TRIM(ul.upstream_model), ''), NULLIF(TRIM(ul.model), '')),
		                        CASE WHEN TRIM(COALESCE(ul.requested_model, '')) = '' THEN ul.model ELSE ul.requested_model END)
		       END
		FROM usage_logs ul
		LEFT JOIN users u ON u.id = ul.user_id
		LEFT JOIN api_keys k ON k.id = ul.api_key_id
		LEFT JOIN groups g ON g.id = ul.group_id AND g.deleted_at IS NULL
		WHERE %s ORDER BY ul.created_at DESC, ul.id DESC LIMIT $%d OFFSET $%d`, where, limitPos, offsetPos), args...)
	if err != nil {
		return nil, 0, err
	}
	// Release listing rows after normal scanning or an early error. Close failures
	// are ignored here, while scan and iteration failures discard the partial list.
	defer func() { _ = rows.Close() }()
	items := make([]team.TeamUsageLogItem, 0, query.Limit)
	for rows.Next() {
		var item team.TeamUsageLogItem
		if err := rows.Scan(&item.ID, &item.ActorUserID, &item.ActorEmail, &item.APIKeyID, &item.APIKeyName, &item.RequestID, &item.Model, &item.ActualCost, &item.InputTokens, &item.OutputTokens, &item.CreatedAt, &item.ResponseModel); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
