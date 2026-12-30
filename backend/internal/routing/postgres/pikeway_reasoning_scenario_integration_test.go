//go:build integration

package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
	"github.com/TokenFlux/TokenRouter/migrations"
)

// pikeway_reasoning_scenario_integration_test.go verifies additive migration and price-map persistence.

// TestReasoningEffortMigrationAndRoundTrip preserves legacy defaults and clears maps on replay.
func TestReasoningEffortMigrationAndRoundTrip(t *testing.T) {
	db := postgrescontainer.New(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `ALTER TABLE pricing_config_model_pricing DROP COLUMN reasoning_effort_multipliers`)
	require.NoError(t, err)
	var id int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO pricing_configs(name) VALUES ('effort') RETURNING id`).Scan(&id))
	_, err = db.ExecContext(ctx, `INSERT INTO pricing_config_model_pricing(pricing_config_id,models,billing_mode,max_reasoning_effort_multiplier) VALUES ($1,'["legacy"]','token',3)`, id)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("9003_pricing_reasoning_effort_multipliers.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	store := NewPricingConfigStore(db)
	rows, err := store.ListModelPricing(ctx, id)
	require.NoError(t, err)
	require.Empty(t, rows[0].ReasoningEffortMultipliers)
	require.Equal(t, 3.0, *rows[0].MaxReasoningEffortMultiplier)
	entry := rows[0]
	entry.ReasoningEffortMultipliers = map[string]float64{"none": 0.5, "high": 2, "max": 1}
	require.NoError(t, store.UpdateModelPricing(ctx, &entry))
	loaded, err := store.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, entry.ReasoningEffortMultipliers, loaded.ModelPricing[0].ReasoningEffortMultipliers)
	require.NoError(t, store.ReplaceModelPricing(ctx, id, []pricing.ModelPricingEntry{entry}))
	all, err := store.ListAll(ctx)
	require.NoError(t, err)
	require.Equal(t, entry.ReasoningEffortMultipliers, all[0].ModelPricing[0].ReasoningEffortMultipliers)
	// A later child failure rolls back the replaced parent and its effort map.
	broken := entry.Clone()
	broken.ReasoningEffortMultipliers["high"] = 9
	broken.Intervals = []pricing.PricingInterval{{TierLabel: strings.Repeat("x", 1000), InputPrice: new(1.0)}}
	require.Error(t, store.ReplaceModelPricing(ctx, id, []pricing.ModelPricingEntry{broken}))
	rows, err = store.ListModelPricing(ctx, id)
	require.NoError(t, err)
	require.Equal(t, entry.ReasoningEffortMultipliers, rows[0].ReasoningEffortMultipliers)
	rows[0].ReasoningEffortMultipliers = nil
	require.NoError(t, store.UpdateModelPricing(ctx, &rows[0]))
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	rows, err = store.ListModelPricing(ctx, id)
	require.NoError(t, err)
	require.Empty(t, rows[0].ReasoningEffortMultipliers)
	require.Equal(t, 3.0, *rows[0].MaxReasoningEffortMultiplier)
}
