//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/egress"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// Proxy expiration crosses proxy and provider rows, and a paused provider keeps
// its place in background refresh. Both depend on PostgreSQL predicates.

// TestProxyExpiryFollowsLatestSettings expires a chain of proxies one after the
// other. The provider moves each time and keeps its first origin, a proxy
// renewed after the sweep's snapshot is left alone, and a paused provider
// remains a token refresh candidate.
func TestProxyExpiryFollowsLatestSettings(t *testing.T) {
	f := newDatabaseFixture(t)
	ctx := t.Context()
	store := provideEgressProxyStore(f.client, f.db)
	create := func(name string) *egress.Proxy {
		proxy := &egress.Proxy{Name: name, Protocol: "http", Host: name + ".example", Port: 8080, Status: egress.StatusActive, FallbackMode: egress.FallbackModeNone}
		require.NoError(t, store.Create(ctx, proxy))
		return proxy
	}
	first, middle, last := create("first"), create("middle"), create("last")
	// SQL builds the chain because an Ent write of backup_proxy_id also links the
	// backup back to its owner, which leaves room for only one link per proxy.
	_, err := f.db.ExecContext(ctx, `UPDATE proxies SET fallback_mode=$1, backup_proxy_id=CASE id WHEN $2 THEN $3::bigint ELSE $4::bigint END WHERE id IN ($2,$3)`,
		egress.FallbackModeProxy, first.ID, middle.ID, last.ID)
	require.NoError(t, err)
	row, err := f.client.Provider.Create().
		SetName("test-expiry-provider").SetPlatform(capability.PlatformAntigravity).SetType(capability.ProviderTypeOAuth).
		SetCredentials(map[string]any{"refresh_token": "refresh"}).SetProxyID(first.ID).SetSchedulable(false).
		Save(ctx)
	require.NoError(t, err)

	expire := func(proxy *egress.Proxy) {
		_, err := f.db.ExecContext(ctx, `UPDATE proxies SET expires_at=NOW()-INTERVAL '1 minute' WHERE id=$1`, proxy.ID)
		require.NoError(t, err)
	}
	for _, step := range []struct {
		expired *egress.Proxy // proxy reaching its deadline
		target  int64         // proxy the provider uses afterwards
	}{{first, middle.ID}, {middle, last.ID}} {
		expire(step.expired)
		moved, err := store.SweepExpiredProxies(ctx, time.Now())
		require.NoError(t, err)
		require.Equal(t, int64(1), moved)
		current, err := f.client.Provider.Get(ctx, row.ID)
		require.NoError(t, err)
		require.Equal(t, step.target, *current.ProxyID)
		require.Equal(t, first.ID, *current.ProxyFallbackOriginID)
	}

	// Renew a proxy between the sweep's snapshot and its write. The held row lock
	// makes the write wait, and its predicate then rejects the changed deadline.
	expire(last)
	tx, err := f.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `UPDATE proxies SET expires_at=NOW()+INTERVAL '1 day' WHERE id=$1`, last.ID)
	require.NoError(t, err)
	swept := make(chan error, 1)
	go func() {
		_, err := store.SweepExpiredProxies(ctx, time.Now())
		swept <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		return f.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE '%UPDATE proxies SET status%')`).Scan(&waiting) == nil && waiting
	}, 10*time.Second, 20*time.Millisecond)
	require.NoError(t, tx.Commit())
	require.NoError(t, <-swept)
	renewed, err := store.GetByID(ctx, last.ID)
	require.NoError(t, err)
	require.Equal(t, egress.StatusActive, renewed.Status)

	page, err := NewProviderStoreForTest(f.client, f.db, nil).ListOAuthRefreshCandidatePage(ctx, provider.OAuthRefreshPageOptions{
		Platforms: []string{capability.PlatformAntigravity}, Limit: 10, ActiveOnly: true, RequireRefreshToken: true,
	})
	require.NoError(t, err)
	require.Len(t, page.Providers, 1)
	require.Equal(t, row.ID, page.Providers[0].ID)
}
