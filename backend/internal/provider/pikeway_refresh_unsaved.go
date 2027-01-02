package provider

import (
	"context"
	"errors"
)

// pikeway_refresh_unsaved.go is a Pikeway addition: it keeps exchanged
// credentials that could not be written. The upstream has already spent the old
// refresh token, so asking again with the stored one would end in invalid_grant
// and sign the account out. The idea comes from Magpie.
//
// They live in memory only: a process that ends before the write succeeds loses
// them. Access to one provider's entry is serialized by its refresh lock.

type unsavedRefresh struct {
	attempted   *Record
	credentials map[string]any
}

// pikewayPersist is persistRefreshedCredentials that keeps the credentials when
// their write failed or its result is unknown.
func (api *OAuthRefreshAPI) pikewayPersist(ctx context.Context, cacheKey string, attempted *Record, credentials map[string]any) (*Record, bool, error) {
	saved, applied, err := api.persistRefreshedCredentials(ctx, cacheKey, attempted, credentials)
	if err == nil || errors.Is(err, ErrRefreshProviderStateChanged) {
		api.unsaved.Delete(attempted.ID)
		return saved, applied, err
	}
	api.unsaved.Store(attempted.ID, unsavedRefresh{attempted: attempted, credentials: CloneValues(credentials)})
	return saved, applied, err
}

// pikewaySaveUnsaved writes the credentials kept for a provider, if any, before
// another exchange is considered. It reports whether they are now stored. Newer
// credentials in the row win, and a deleted provider drops them. Any other error
// must stop the caller, because the stored refresh token is already spent.
func (api *OAuthRefreshAPI) pikewaySaveUnsaved(ctx context.Context, id int64, cacheKey string) (bool, error) {
	value, ok := api.unsaved.Load(id)
	if !ok {
		return false, nil
	}
	kept, ok := value.(unsavedRefresh)
	if !ok {
		return false, nil
	}
	_, applied, err := api.pikewayPersist(ctx, cacheKey, kept.attempted, kept.credentials)
	if errors.Is(err, ErrRefreshProviderStateChanged) {
		return false, nil
	}
	if err == nil && applied {
		api.options.Info("oauth_refresh_unsaved_credentials_saved", "provider_id", id, "platform", kept.attempted.Platform)
	}
	return applied, err
}
