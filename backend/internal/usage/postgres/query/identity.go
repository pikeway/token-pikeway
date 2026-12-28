package query

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/lib/pq"

	dbuser "github.com/TokenFlux/TokenRouter/ent/user"
	infra "github.com/TokenFlux/TokenRouter/internal/infra/postgres"
	"github.com/TokenFlux/TokenRouter/internal/pkg/pagination"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// identity.go orders identity queries by usage activity and reads users' latest
// usage timestamps.
// User activity reads come from usage_user_activity, whose timestamps are
// maintained with usage-record changes. Identity ordering joins that summary so
// users without usage activity participate with null values, while a batch
// lookup returns UTC timestamps only for users with stored activity.

// IdentityUserLastUsedAtOrder builds user ordering by the persisted activity
// summary. Ascending order puts missing activity first and breaks ties by
// ascending user ID; every other sortOrder selects descending values, missing
// activity last, and descending IDs.
// @project-doc docs/operations/observability_and_data_lifecycle.md#user_activity_summary
func IdentityUserLastUsedAtOrder(sortOrder string) []func(*entsql.Selector) {
	orderExpr := func(direction, nulls string, tieOrder func(string) string) func(*entsql.Selector) {
		return func(s *entsql.Selector) {
			activity := entsql.Table("usage_user_activity").As("user_activity")
			s.LeftJoin(activity).On(s.C(dbuser.FieldID), activity.C("user_id"))
			s.OrderExpr(entsql.Expr(activity.C("last_used_at") + " " + direction + " NULLS " + nulls))
			s.OrderBy(tieOrder(s.C(dbuser.FieldID)))
		}
	}

	if sortOrder == pagination.SortOrderAsc {
		return []func(*entsql.Selector){
			orderExpr("ASC", "FIRST", entsql.Asc),
		}
	}
	return []func(*entsql.Selector){
		orderExpr("DESC", "LAST", entsql.Desc),
	}
}

// IdentityUserUsageOrder builds user ordering by the cost shown in the usage
// columns of the admin user list. sortBy is usage or usage_<platform> followed by
// _today or _total, where total means the last 30 days; other names return false.
// Users without usage count as zero and IDs break ties, so pages stay stable. The
// database session uses the configured server timezone, which decides when today
// starts.
func IdentityUserUsageOrder(sortBy, sortOrder string) ([]func(*entsql.Selector), bool) {
	column, today := strings.CutSuffix(sortBy, "_today")
	if !today {
		var total bool
		if column, total = strings.CutSuffix(sortBy, "_total"); !total {
			return nil, false
		}
	}
	var platform string
	if column != "usage" {
		var ok bool
		platform, ok = strings.CutPrefix(column, "usage_")
		if !ok || !slices.Contains(sortableUsagePlatforms, platform) {
			return nil, false
		}
	}
	direction := "DESC"
	if sortOrder == pagination.SortOrderAsc {
		direction = "ASC"
	}
	return []func(*entsql.Selector){func(s *entsql.Selector) {
		logs := entsql.Table("usage_logs").As("ul")
		period := "ul.created_at >= now() - interval '30 days' AND ul.created_at < now()"
		if today {
			period = "ul.created_at >= date_trunc('day', now())"
		}
		usage := entsql.Select(logs.C("user_id")).
			AppendSelectExpr(entsql.Expr("SUM(ul.actual_cost) AS cost")).
			From(logs).
			Where(entsql.ExprP("ul.actual_cost > 0 AND " + period)).
			GroupBy(logs.C("user_id"))
		if platform != "" {
			usage.Where(entsql.EQ(logs.C("platform"), platform))
		}
		usage.As("user_usage")
		s.LeftJoin(usage).On(s.C(dbuser.FieldID), usage.C("user_id"))
		s.OrderExpr(entsql.Expr("COALESCE(" + usage.C("cost") + ", 0) " + direction))
		s.OrderExpr(entsql.Expr(s.C(dbuser.FieldID) + " " + direction))
	}}, true
}

// sortableUsagePlatforms lists the platforms that have a usage column in the admin
// user list.
var sortableUsagePlatforms = []string{
	capability.PlatformAnthropic, capability.PlatformOpenAI, capability.PlatformGemini,
	capability.PlatformAntigravity, capability.PlatformQoder,
}

// GetLatestUsedAtByUserIDs returns UTC activity timestamps for the requested
// users. Empty IDs produce an allocated empty map before executor validation;
// absent summary rows are omitted, and a nil executor with nonempty IDs returns
// an error.
func GetLatestUsedAtByUserIDs(ctx context.Context, db infra.Executor, userIDs []int64) (map[int64]*time.Time, error) {
	result := make(map[int64]*time.Time, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	if db == nil {
		return nil, fmt.Errorf("sql executor is not configured")
	}

	const query = `
		SELECT user_id, last_used_at
		FROM usage_user_activity
		WHERE user_id = ANY($1)
	`

	rows, err := db.QueryContext(ctx, query, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	// Release the acquired result rows on every exit. Close errors are ignored
	// here; query, scan, and iteration errors still reach identity callers.
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			userID     int64
			lastUsedAt time.Time
		)
		if scanErr := rows.Scan(&userID, &lastUsedAt); scanErr != nil {
			return nil, scanErr
		}
		// Normalize each stored instant to UTC so identity views share one
		// representation regardless of the SQL connection's returned timezone.
		ts := lastUsedAt.UTC()
		result[userID] = &ts
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
