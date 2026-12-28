package provider

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_quota_test.go checks who may write the customer switch and that the
// scheduler honors it.

func TestPikewayUserOffPolicy(t *testing.T) {
	require.Equal(t, SchedulerSyncBucket, LookupExtraSchedulerSyncMode(PikewayUserOffExtraKey))
	require.Equal(t, SchedulerSyncNone, LookupExtraSchedulerSyncMode(PikewayAntigravityQuotaExtraKey))
	require.Equal(t, true, FilterSchedulerExtra(map[string]any{PikewayUserOffExtraKey: true})[PikewayUserOffExtraKey])

	// The provider form sends back the whole Extra it once loaded.
	next := map[string]any{"note": "new", PikewayUserOffExtraKey: false, PikewayUserOffByExtraKey: 1}
	RestoreManagedConfigurationExtra(next, map[string]any{PikewayUserOffExtraKey: true, "note": "old"})
	require.Equal(t, map[string]any{"note": "new", PikewayUserOffExtraKey: true}, next)

	r := &Record{Status: StatusActive, Schedulable: true, Extra: map[string]any{PikewayUserOffExtraKey: true}}
	require.False(t, r.IsSchedulable())
	r.Extra[PikewayUserOffExtraKey] = false
	require.True(t, r.IsSchedulable())
}
