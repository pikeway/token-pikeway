//go:build integration

package migrations_test

import (
	"context"
	"database/sql"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/postgres"
	dbmigrations "github.com/TokenFlux/TokenRouter/migrations"
)

// TestMigration9054MarksNoExistingCacheWriteAsEstimated upgrades the schema that
// precedes the column. Existing usage rows keep their storage and read false, a
// blocked upgrade gives up instead of queueing usage writes behind it, and a
// repeated run changes nothing.
func TestMigration9054MarksNoExistingCacheWriteAsEstimated(t *testing.T) {
	const name = "9054_usage_cache_write_estimated.sql"
	ctx := context.Background()
	db, _ := historicalDB(t, "9054_")
	content, err := dbmigrations.FS.ReadFile(name)
	require.NoError(t, err)

	// Only the usage table matters here, so its parents are left out.
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, `SET session_replication_role = replica;
		INSERT INTO usage_logs (user_id, billing_user_id, api_key_id, provider_id, request_id, model, actual_cost)
		SELECT 1, 1, 1, 1, 'old-' || n, 'm', 0.123 FROM generate_series(1, 1000) n;
		SET session_replication_role = DEFAULT`)
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	filenode := func() (id int64) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT pg_relation_filenode('usage_logs')`).Scan(&id))
		return id
	}
	before := filenode()

	reader, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = reader.ExecContext(ctx, `SELECT 1 FROM usage_logs LIMIT 1`)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(content))
	require.ErrorContains(t, err, "lock timeout")
	require.NoError(t, tx.Rollback())
	require.NoError(t, reader.Rollback())

	source := fstest.MapFS{name: &fstest.MapFile{Data: content}}
	require.NoError(t, postgres.ApplyMigrations(ctx, db, source))
	require.NoError(t, postgres.ApplyMigrations(ctx, db, source))
	require.Equal(t, before, filenode(), "the table must not be rewritten")

	var unchanged int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM usage_logs WHERE NOT cache_write_estimated AND actual_cost = 0.123`).Scan(&unchanged))
	require.Equal(t, 1000, unchanged)
	var dataType, nullable string
	var columnDefault sql.NullString
	require.NoError(t, db.QueryRowContext(ctx, `SELECT data_type, is_nullable, column_default FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'usage_logs' AND column_name = 'cache_write_estimated'`).Scan(&dataType, &nullable, &columnDefault))
	require.Equal(t, "boolean", dataType)
	require.Equal(t, "NO", nullable)
	require.Equal(t, "false", columnDefault.String)
}
