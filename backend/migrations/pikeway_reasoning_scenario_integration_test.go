//go:build integration

package migrations_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	postgresinfra "github.com/TokenFlux/TokenRouter/internal/infra/postgres"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
	"github.com/TokenFlux/TokenRouter/migrations"
)

// pikeway_reasoning_scenario_integration_test.go verifies additive effort storage
// against a real PostgreSQL schema, including full migration runner replay.

func TestPikewayReasoningMigrationReplay(t *testing.T) {
	db := postgrescontainer.New(t)
	ctx := t.Context()
	var id int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO pricing_configs(name) VALUES ('effort-migration') RETURNING id`).Scan(&id))
	_, err := db.ExecContext(ctx, `ALTER TABLE pricing_config_model_pricing DROP COLUMN reasoning_effort_multipliers`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO pricing_config_model_pricing(pricing_config_id,models,billing_mode,max_reasoning_effort_multiplier) VALUES($1,'["legacy"]','token',3)`, id)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("9003_pricing_reasoning_effort_multipliers.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	var factors string
	var legacy float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT reasoning_effort_multipliers::text,max_reasoning_effort_multiplier FROM pricing_config_model_pricing WHERE pricing_config_id=$1`, id).Scan(&factors, &legacy))
	require.Equal(t, "{}", factors)
	require.Equal(t, 3.0, legacy)
	_, err = db.ExecContext(ctx, `UPDATE pricing_config_model_pricing SET reasoning_effort_multipliers='{"high":2,"max":1}' WHERE pricing_config_id=$1`, id)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT reasoning_effort_multipliers::text FROM pricing_config_model_pricing WHERE pricing_config_id=$1`, id).Scan(&factors))
	require.JSONEq(t, `{"high":2,"max":1}`, factors)
	_, err = db.ExecContext(ctx, `UPDATE pricing_config_model_pricing SET reasoning_effort_multipliers='{}' WHERE pricing_config_id=$1`, id)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT reasoning_effort_multipliers::text FROM pricing_config_model_pricing WHERE pricing_config_id=$1`, id).Scan(&factors))
	require.Equal(t, "{}", factors)
	require.NoError(t, postgresinfra.ApplyMigrations(ctx, db, migrations.FS))
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE filename='9003_pricing_reasoning_effort_multipliers.sql'`).Scan(&count))
	require.Equal(t, 1, count)
}
