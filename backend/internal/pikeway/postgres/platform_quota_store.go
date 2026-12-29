package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
)

// platform_quota_store.go keeps the users' platform limits. Spending is summed
// from usage_logs, so there is no second counter that could drift.

// PlatformQuotaStore implements pikeway.PlatformQuotaStore.
type PlatformQuotaStore struct{ db *sql.DB }

func NewPlatformQuotaStore(db *sql.DB) *PlatformQuotaStore { return &PlatformQuotaStore{db: db} }

// Limits returns every stored limit by user and platform.
func (s *PlatformQuotaStore) Limits(ctx context.Context) (map[int64]map[string]pikeway.PlatformQuota, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, platform, daily_limit_usd, weekly_limit_usd, monthly_limit_usd FROM pikeway_user_platform_quotas`)
	if err != nil {
		return nil, fmt.Errorf("read platform limits: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]map[string]pikeway.PlatformQuota{}
	for rows.Next() {
		var user int64
		var platform string
		var q pikeway.PlatformQuota
		if err := rows.Scan(&user, &platform, &q.Daily, &q.Weekly, &q.Monthly); err != nil {
			return nil, err
		}
		if out[user] == nil {
			out[user] = map[string]pikeway.PlatformQuota{}
		}
		out[user][platform] = q
	}
	return out, rows.Err()
}

// Replace stores the complete set of one user's limits.
func (s *PlatformQuotaStore) Replace(ctx context.Context, user int64, limits map[string]pikeway.PlatformQuota) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// The user row serializes two administrators saving at once.
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, user).Scan(&id)
	if err == sql.ErrNoRows {
		return pikeway.ErrPlatformQuotaUser
	} else if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM pikeway_user_platform_quotas WHERE user_id = $1`, user); err != nil {
		return err
	}
	for platform, q := range limits {
		if _, err := tx.ExecContext(ctx, `INSERT INTO pikeway_user_platform_quotas (user_id, platform, daily_limit_usd, weekly_limit_usd, monthly_limit_usd) VALUES ($1,$2,$3,$4,$5)`,
			user, platform, q.Daily, q.Weekly, q.Monthly); err != nil {
			return fmt.Errorf("save platform limit: %w", err)
		}
	}
	return tx.Commit()
}

// Spent sums what the user was charged per platform since each of the three times.
func (s *PlatformQuotaStore) Spent(ctx context.Context, user int64, day, week, month time.Time) (map[string]pikeway.PlatformSpend, error) {
	first := month
	if week.Before(first) {
		first = week
	}
	rows, err := s.db.QueryContext(ctx, `SELECT platform,
			COALESCE(SUM(actual_cost) FILTER (WHERE created_at >= $2), 0),
			COALESCE(SUM(actual_cost) FILTER (WHERE created_at >= $3), 0),
			COALESCE(SUM(actual_cost) FILTER (WHERE created_at >= $4), 0)
		FROM usage_logs WHERE billing_user_id = $1 AND created_at >= $5 GROUP BY platform`, user, day, week, month, first)
	if err != nil {
		return nil, fmt.Errorf("sum platform spending: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]pikeway.PlatformSpend{}
	for rows.Next() {
		var platform string
		var spend pikeway.PlatformSpend
		if err := rows.Scan(&platform, &spend.Daily, &spend.Weekly, &spend.Monthly); err != nil {
			return nil, err
		}
		out[platform] = spend
	}
	return out, rows.Err()
}
