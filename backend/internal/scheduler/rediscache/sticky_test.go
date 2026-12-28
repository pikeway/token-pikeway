package rediscache

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// TestReplaceSessionProviderIDKeepsForeignBinding requires that a late change
// only touches the bindings it names.
func TestReplaceSessionProviderIDKeepsForeignBinding(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewStickyCache(client)
	for _, tc := range []struct {
		name          string
		before, after int64                       // stored binding, zero means none
		change        scheduler.StickyReplacement // requested change
	}{
		{"rollback restores", 8, 3, scheduler.StickyReplacement{From: []int64{7, 8}, To: 3}},
		{"rollback deletes", 8, 0, scheduler.StickyReplacement{From: []int64{8}}},
		{"rollback keeps another request's binding", 5, 5, scheduler.StickyReplacement{From: []int64{8}, To: 3}},
		{"rollback does not create", 0, 0, scheduler.StickyReplacement{From: []int64{8}, To: 3}},
		{"rebind creates", 0, 9, scheduler.StickyReplacement{From: []int64{3}, To: 9, Absent: true}},
		{"rebind replaces the old one", 3, 9, scheduler.StickyReplacement{From: []int64{3}, To: 9, Absent: true}},
		{"rebind keeps a newer one", 5, 5, scheduler.StickyReplacement{From: []int64{3}, To: 9, Absent: true}},
		{"same binding is renewed", 9, 9, scheduler.StickyReplacement{To: 9, Absent: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server.FlushAll()
			if tc.before != 0 {
				require.NoError(t, cache.SetSessionProviderID(t.Context(), 1, "s", tc.before, time.Second))
			}
			require.NoError(t, cache.ReplaceSessionProviderID(t.Context(), 1, "s", tc.change, time.Hour))
			got, err := cache.GetSessionProviderID(t.Context(), 1, "s")
			if tc.after == 0 {
				require.ErrorIs(t, err, redis.Nil)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.after, got)
			if tc.before != tc.after || tc.change.To == tc.after {
				require.Greater(t, server.TTL(buildSessionKey(1, "s")), time.Minute)
			}
		})
	}
}
