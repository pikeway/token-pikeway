package provider

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_refresh_unsaved_test.go checks that a spent refresh token is never
// sent again after its replacement could not be written.

func newUnsavedFixture() (*refreshAPIProviderRepo, *refreshAPIExecutorStub, *OAuthRefreshAPI) {
	repo := &refreshAPIProviderRepo{updateErr: errors.New("disk full"), provider: &Record{
		ID: 8001, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth, Status: billing.StatusActive,
		Credentials: map[string]any{"access_token": "old-access", "refresh_token": "old-refresh"},
	}}
	executor := &refreshAPIExecutorStub{needsRefresh: true, credentials: map[string]any{"access_token": "new-access", "refresh_token": "new-refresh"}}
	return repo, executor, newRefreshAPIForTest(repo, nil)
}

func TestRefreshUnsavedCredentialsAreWrittenNotExchangedAgain(t *testing.T) {
	repo, executor, api := newUnsavedFixture()
	ctx := context.Background()
	for range 2 {
		_, err := api.RefreshIfNeeded(ctx, repo.provider, executor, time.Hour)
		require.ErrorIs(t, err, ErrRefreshCredentialPersist)
		require.Equal(t, 1, executor.refreshCalls, "the spent token is not sent again")
	}

	repo.updateErr = nil
	executor.needsRefresh = false // the saved token is fresh
	result, err := api.RefreshIfNeeded(ctx, repo.provider, executor, time.Hour)
	require.NoError(t, err)
	require.True(t, result.Refreshed, "callers run their work after a refresh")
	require.Equal(t, "new-refresh", repo.provider.Credentials["refresh_token"])
	require.Equal(t, "new-access", result.NewCredentials["access_token"])
	require.Equal(t, 1, executor.refreshCalls)

	result, err = api.RefreshIfNeeded(ctx, repo.provider, executor, time.Hour)
	require.NoError(t, err)
	require.False(t, result.Refreshed, "only once")
}

func TestRefreshUnsavedCredentialsThatExpiredMeanwhile(t *testing.T) {
	repo, executor, api := newUnsavedFixture()
	_, err := api.RefreshIfNeeded(context.Background(), repo.provider, executor, time.Hour)
	require.Error(t, err)

	repo.updateErr = nil
	executor.onRefresh = func() {
		require.Equal(t, "new-refresh", repo.provider.Credentials["refresh_token"], "the next exchange uses the saved token")
	}
	_, err = api.RefreshIfNeeded(context.Background(), repo.provider, executor, time.Hour)
	require.NoError(t, err)
	require.Equal(t, 2, executor.refreshCalls)
}

func TestRefreshUnsavedCredentialsYieldToNewerOnes(t *testing.T) {
	repo, executor, api := newUnsavedFixture()
	_, err := api.RefreshIfNeeded(context.Background(), repo.provider, executor, time.Hour)
	require.Error(t, err)

	repo.updateErr = nil
	executor.needsRefresh = false
	signedIn := *repo.provider
	signedIn.Credentials = map[string]any{"access_token": "admin-access", "refresh_token": "admin-refresh"}
	repo.provider = &signedIn
	result, err := api.RefreshIfNeeded(context.Background(), repo.provider, executor, time.Hour)
	require.NoError(t, err)
	require.False(t, result.Refreshed)
	require.Equal(t, "admin-refresh", repo.provider.Credentials["refresh_token"])
	_, kept := api.unsaved.Load(repo.provider.ID)
	require.False(t, kept)
}
