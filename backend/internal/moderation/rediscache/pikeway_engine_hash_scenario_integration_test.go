//go:build integration

package rediscache

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/testutil/rediscontainer"
)

// pikeway_engine_hash_scenario_integration_test.go checks hash.go's shared
// confirmed-block cache remains available across audit engine changes.
func TestPikewayEngineSharedConfirmedHash(t *testing.T) {
	client := rediscontainer.New(t)
	cache := NewContentModerationHashCache(client)
	hash := strings.Repeat("a", 64)
	require.NoError(t, cache.RecordFlaggedInputHash(t.Context(), hash))
	blocked, err := cache.HasFlaggedInputHash(t.Context(), hash)
	require.NoError(t, err)
	require.True(t, blocked)
	count, err := cache.CountFlaggedInputHashes(t.Context())
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
	deleted, err := cache.DeleteFlaggedInputHash(t.Context(), hash)
	require.NoError(t, err)
	require.True(t, deleted)
}
