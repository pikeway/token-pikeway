//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

func TestPlatformQuotaStore(t *testing.T) {
	db := postgrescontainer.New(t)
	ctx, s := t.Context(), NewPlatformQuotaStore(db)
	var user, other, key, provider int64
	require.NoError(t, db.QueryRow(`INSERT INTO users (email, password_hash) VALUES ('u@example.com', 'x') RETURNING id`).Scan(&user))
	require.NoError(t, db.QueryRow(`INSERT INTO users (email, password_hash) VALUES ('o@example.com', 'x') RETURNING id`).Scan(&other))
	require.NoError(t, db.QueryRow(`INSERT INTO api_keys (user_id, key, name) VALUES ($1, 'k', 'k') RETURNING id`, user).Scan(&key))
	require.NoError(t, db.QueryRow(`INSERT INTO providers (name, platform, type) VALUES ('p', 'openai', 'oauth') RETURNING id`).Scan(&provider))

	usd := func(v float64) *float64 { return &v }
	require.NoError(t, s.Replace(ctx, user, map[string]pikeway.PlatformQuota{"openai": {Daily: usd(1.5)}, "gemini": {Monthly: usd(0)}}))
	require.NoError(t, s.Replace(ctx, user, map[string]pikeway.PlatformQuota{"openai": {Daily: usd(2), Weekly: usd(9)}}))
	limits, err := s.Limits(ctx)
	require.NoError(t, err)
	require.Equal(t, map[int64]map[string]pikeway.PlatformQuota{user: {"openai": {Daily: usd(2), Weekly: usd(9)}}}, limits)
	require.ErrorIs(t, s.Replace(ctx, 999, nil), pikeway.ErrPlatformQuotaUser)

	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	week, day := month.AddDate(0, 0, 27), month.AddDate(0, 0, 28)
	for i, row := range []struct {
		at       time.Time
		platform string
		payer    int64
		cost     float64
	}{{day.Add(time.Hour), "openai", user, 1}, {week.Add(time.Hour), "openai", user, 2}, {month, "openai", user, 4}, {month.Add(-time.Second), "openai", user, 8}, {day, "gemini", user, 16}, {day, "openai", other, 32}} {
		_, err := db.Exec(`INSERT INTO usage_logs (user_id, billing_user_id, api_key_id, provider_id, request_id, model, platform, actual_cost, created_at) VALUES ($1,$2,$3,$4,$5,'m',$6,$7,$8)`,
			user, row.payer, key, provider, i, row.platform, row.cost, row.at)
		require.NoError(t, err)
	}
	spent, err := s.Spent(ctx, user, day, week, month)
	require.NoError(t, err)
	require.Equal(t, map[string]pikeway.PlatformSpend{"openai": {Daily: 1, Weekly: 3, Monthly: 7}, "gemini": {Daily: 16, Weekly: 16, Monthly: 16}}, spent)
}
