package provider

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/ops"
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// TestPikewayUpdateRequiresChecksum verifies that missing integrity metadata
// prevents downloads, staging, and replacement of the installed executable.
func TestPikewayUpdateRequiresChecksum(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "server")
	require.NoError(t, os.WriteFile(exe, []byte("old"), 0o755))
	var downloads []string
	installer := NewBinaryInstaller(binaryFixtureClient{downloads: &downloads}, func() (string, error) { return exe, nil })
	name := "tokenrouter_" + installer.getArchiveName() + ".tar.gz"
	err := installer.Apply(t.Context(), []ops.Asset{{Name: name, DownloadURL: "https://github.com/fixture/" + name}})
	require.Equal(t, "RELEASE_ASSET_CHECKSUM_FAILED", apperror.Reason(err))
	require.Empty(t, downloads)
	content, readErr := os.ReadFile(exe)
	require.NoError(t, readErr)
	require.Equal(t, "old", string(content))
	entries, readErr := os.ReadDir(filepath.Dir(exe))
	require.NoError(t, readErr)
	require.Len(t, entries, 1)
}
