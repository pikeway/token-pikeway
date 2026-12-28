package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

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
}
