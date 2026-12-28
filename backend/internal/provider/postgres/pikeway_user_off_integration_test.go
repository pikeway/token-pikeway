//go:build integration

package postgres

import (
	"testing"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/ent"
	_ "github.com/TokenFlux/TokenRouter/ent/runtime"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

// pikeway_user_off.go filters providers in PostgreSQL. This scenario runs the
// predicate against real rows, including ones without the key.

// TestPikewayUserOffLeavesScheduling checks that only the switched-off provider
// disappears from the schedulable lists.
func TestPikewayUserOffLeavesScheduling(t *testing.T) {
	db := postgrescontainer.New(t)
	client := ent.NewClient(ent.Driver(sql.OpenDB(dialect.Postgres, db)))
	store := NewProviderStore(client, db, ProviderStoreOptions{Group: func(g *ent.Group) *accessview.GroupConfig {
		return &accessview.GroupConfig{ID: g.ID}
	}})
	ctx := t.Context()
	group, err := client.Group.Create().SetName("pool").Save(ctx)
	require.NoError(t, err)

	var want, all []int64
	for _, tc := range []struct {
		name  string         // provider name
		extra map[string]any // stored extra fields
		on    bool           // whether scheduling may still pick it
	}{
		{"no-key", map[string]any{}, true},
		{"switched-on", map[string]any{provider.PikewayUserOffExtraKey: false}, true},
		{"switched-off", map[string]any{provider.PikewayUserOffExtraKey: true}, false},
	} {
		p, err := client.Provider.Create().SetName(tc.name).SetPlatform("anthropic").SetType("oauth").
			SetCredentials(map[string]any{}).SetExtra(tc.extra).Save(ctx)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `INSERT INTO provider_groups (provider_id, group_id, created_at) VALUES ($1, $2, NOW())`, p.ID, group.ID)
		require.NoError(t, err)
		all = append(all, p.ID)
		if tc.on {
			want = append(want, p.ID)
		}
	}
	require.Len(t, all, 3)

	ids := func(rows []provider.Record) []int64 {
		out := make([]int64, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	byPlatform, err := store.ListSchedulableByPlatform(ctx, "anthropic")
	require.NoError(t, err)
	require.ElementsMatch(t, want, ids(byPlatform))
	byGroup, err := store.ListSchedulableByGroupIDAndPlatform(ctx, group.ID, "anthropic")
	require.NoError(t, err)
	require.ElementsMatch(t, want, ids(byGroup))
	_, err = store.ListSchedulableCapacityByGroupIDs(ctx, []int64{group.ID})
	require.NoError(t, err)
}
