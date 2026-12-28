//go:build integration

package app

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestRevokedTokenErrorRequiresCurrentCredentials keeps a reauthorized provider
// usable and marks the one whose stored credentials were rejected.
func TestRevokedTokenErrorRequiresCurrentCredentials(t *testing.T) {
	f := newDatabaseFixture(t)
	ctx := t.Context()
	store := NewProviderStoreForTest(f.client, f.db, nil)
	current := map[string]any{"access_token": "new", "refresh_token": "refresh"}
	row, err := f.client.Provider.Create().
		SetName("test-revoked-token").SetPlatform(capability.PlatformOpenAI).SetType(capability.ProviderTypeOAuth).
		SetCredentials(current).Save(ctx)
	require.NoError(t, err)

	applied, err := store.SetOAuthErrorIfCredentialsUnchanged(ctx, row.ID, capability.PlatformOpenAI, map[string]any{"access_token": "old", "refresh_token": "refresh"}, "revoked")
	require.NoError(t, err)
	require.False(t, applied)
	stored, err := f.client.Provider.Get(ctx, row.ID)
	require.NoError(t, err)
	require.Equal(t, provider.StatusActive, stored.Status)
	require.True(t, stored.Schedulable)

	applied, err = store.SetOAuthErrorIfCredentialsUnchanged(ctx, row.ID, capability.PlatformOpenAI, current, "revoked")
	require.NoError(t, err)
	require.True(t, applied)
	stored, err = f.client.Provider.Get(ctx, row.ID)
	require.NoError(t, err)
	require.Equal(t, provider.StatusError, stored.Status)
	require.False(t, stored.Schedulable)
}
