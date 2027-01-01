//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/contextcache"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

func TestContextCacheStore(t *testing.T) {
	ctx, store := t.Context(), NewContextCacheStore(postgrescontainer.New(t))
	add := func(id string, key int64, expire time.Time) *contextcache.Entry {
		e := &contextcache.Entry{
			PublicID: id, APIKeyID: key, GroupID: 2, ProviderID: 3, UpstreamName: "cachedContents/" + id, Model: "gemini-3.8-flash",
			UpstreamModel: "gemini-3.8-flash", DisplayName: "书", Tokens: 100, Pricing: routing.PricingUsageFields{OriginalModel: "alias"}, ExpireTime: expire,
		}
		require.NoError(t, store.Create(ctx, e))
		return e
	}
	now := time.Now()
	add("stale", 1, now.Add(-48*time.Hour))
	add("expired", 1, now.Add(-time.Minute))
	first, second := add("first", 1, now.Add(time.Hour)), add("second", 1, now.Add(time.Hour))
	add("foreign", 9, now.Add(time.Hour))

	for _, id := range []string{"stale", "expired", "foreign", "unknown"} {
		_, err := store.Get(ctx, 1, 2, id)
		require.ErrorIs(t, err, contextcache.ErrNotFound, id)
	}
	_, err := store.Get(ctx, 1, 8, "first")
	require.ErrorIs(t, err, contextcache.ErrNotFound)
	entry, err := store.Get(ctx, 1, 2, "first")
	require.NoError(t, err)
	require.Equal(t, first.Pricing, entry.Pricing)
	require.Equal(t, "书", entry.DisplayName)

	page, err := store.List(ctx, 1, 2, 0, 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, second.ID, page[0].ID)
	page, err = store.List(ctx, 1, 2, second.ID, 10)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, first.ID, page[0].ID)

	old := *entry
	lock := func(e *contextcache.Entry, lease time.Duration, want bool) {
		t.Helper()
		locked, err := store.Lock(ctx, e, lease)
		require.NoError(t, err)
		require.Equal(t, want, locked)
	}
	lock(entry, time.Minute, true)
	lock(entry, time.Minute, false)
	entry.ExpireTime = entry.ExpireTime.Add(time.Hour)
	require.NoError(t, store.Unlock(ctx, entry))
	lock(&old, time.Minute, false) // its expiration has changed since it was read
	entry, err = store.Get(ctx, 1, 2, "first")
	require.NoError(t, err)
	require.Equal(t, old.ExpireTime.Add(time.Hour), entry.ExpireTime)
	lock(entry, -time.Second, true)
	lock(entry, time.Minute, true) // the previous lease has run out

	require.NoError(t, store.Delete(ctx, entry.ID))
	require.ErrorIs(t, store.Unlock(ctx, entry), contextcache.ErrNotFound)
}
