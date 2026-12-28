package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pkg/pagination"
	sqlitetest "github.com/TokenFlux/TokenRouter/internal/testutil/sqlite"
)

// TestSortedUniqueProviderIDs supplies duplicate, sorted, single, empty, and
// nil ID slices. It checks the returned sorted unique prefix and the preserved
// nil/empty forms for those sampled inputs.
func TestSortedUniqueProviderIDs(t *testing.T) {
	tests := []struct {
		name  string  // ID compaction scenario name
		input []int64 // mutable supplied provider identities
		want  []int64 // expected sorted unique identities
	}{
		{name: "unsorted duplicates", input: []int64{12, 3, 12, 8, 3}, want: []int64{3, 8, 12}},
		{name: "already sorted", input: []int64{3, 8, 12}, want: []int64{3, 8, 12}},
		{name: "single", input: []int64{3}, want: []int64{3}},
		{name: "empty", input: []int64{}, want: []int64{}},
		{name: "nil", input: nil, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, SortedUniqueProviderIDs(tt.input))
		})
	}
}

// TestProxiesCanShareBackup points two proxies at one backup and then clears one
// reference. Both links must hold, the backup must not point back, and clearing
// one link must leave the other intact.
func TestProxiesCanShareBackup(t *testing.T) {
	ctx := t.Context()
	client := sqlitetest.NewClient(t)
	create := func(name string, backup *int64) int64 {
		row, err := client.Proxy.Create().SetName(name).SetProtocol("http").SetHost("proxy.example.com").SetPort(8080).SetNillableBackupProxyID(backup).Save(ctx)
		require.NoError(t, err)
		return row.ID
	}
	backup := create("backup", nil)
	first, second := create("first", &backup), create("second", &backup)
	require.NoError(t, client.Proxy.UpdateOneID(first).ClearBackupProxyID().Exec(ctx))

	for id, want := range map[int64]*int64{backup: nil, first: nil, second: &backup} {
		row, err := client.Proxy.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, want, row.BackupProxyID)
	}

	// A backup may have a backup of its own.
	last := create("last", nil)
	require.NoError(t, client.Proxy.UpdateOneID(backup).SetBackupProxyID(last).Exec(ctx))
	row, err := client.Proxy.Get(ctx, second)
	require.NoError(t, err)
	require.Equal(t, &backup, row.BackupProxyID)
}

// TestProxySearchMatchesHost finds a proxy by part of its host in both listings.
func TestProxySearchMatchesHost(t *testing.T) {
	ctx := t.Context()
	client := sqlitetest.NewClient(t)
	for name, host := range map[string]string{"alpha": "192.0.2.17", "beta": "198.51.100.4"} {
		require.NoError(t, client.Proxy.Create().SetName(name).SetProtocol("http").SetHost(host).SetPort(8080).Exec(ctx))
	}
	rows, _, err := (&ProxyStore{client: client}).ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 10}, "", "", "192.0.2")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "alpha", rows[0].Name)
}
