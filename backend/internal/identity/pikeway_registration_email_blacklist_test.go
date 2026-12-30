package identity

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_registration_email_blacklist_test.go verifies alias matching, cached failures
// and atomic settings publication without account mutations.

type blacklistSettingsRepository struct {
	settings.Repository
	mu           sync.Mutex
	values       map[string]string
	failure      error
	writeFailure error
	reads        int
}

func (r *blacklistSettingsRepository) GetValue(_ context.Context, key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.failure != nil {
		return "", r.failure
	}
	value, ok := r.values[key]
	if !ok {
		return "", settings.ErrSettingNotFound
	}
	return value, nil
}

func (r *blacklistSettingsRepository) SetMultiple(_ context.Context, values map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure != nil {
		return r.failure
	}
	if r.writeFailure != nil {
		return r.writeFailure
	}
	for key, value := range values {
		r.values[key] = value
	}
	return nil
}

func TestRegistrationEmailBlacklistValidationAndAliases(t *testing.T) {
	list, err := NormalizeRegistrationEmailBlacklist([]string{" A.B+tag@Googlemail.COM. ", "a.b+tag@googlemail.com", "", "x.y@other.com"})
	require.NoError(t, err)
	require.Equal(t, []string{"a.b+tag@googlemail.com", "x.y@other.com"}, list)
	for _, invalid := range []string{"@example.com", "a b@example.com", "*@*.com", "a@localhost", "a@b@c.com"} {
		_, err := NormalizeRegistrationEmailBlacklist([]string{invalid})
		require.Error(t, err, invalid)
	}
	large := make([]string, MaxRegistrationEmailBlacklistSize+1)
	for i := range large {
		large[i] = fmt.Sprintf("u%d@example.com", i)
	}
	_, err = NormalizeRegistrationEmailBlacklist(large)
	require.Error(t, err)
	require.Equal(t, []string{"good@example.com"}, ParseRegistrationEmailBlacklist(`["bad","GOOD@example.com","good@example.com"]`))
}

func TestRegistrationEmailBlacklistSaveCacheAndFailure(t *testing.T) {
	ctx := t.Context()
	repo := &blacklistSettingsRepository{values: map[string]string{"other": "retained"}}
	store := settings.New(repo)
	runtime := NewRuntimeSettings(store)
	require.False(t, runtime.IsRegistrationEmailBlacklisted(ctx, "ab@gmail.com"))
	var notifications int
	store.Subscribe(func() { notifications++ })
	saved, added, err := runtime.SetRegistrationEmailBlacklist(ctx, []string{"A.B@googlemail.com", "x.y@other.com"})
	require.NoError(t, err)
	require.Equal(t, saved, added)
	require.Equal(t, 1, notifications)
	require.Equal(t, "retained", repo.values["other"])
	for _, email := range []string{"ab@gmail.com", "a.b+tag@googlemail.com.", "x.y+tag@other.com"} {
		require.True(t, runtime.IsRegistrationEmailBlacklisted(ctx, email), email)
	}
	require.False(t, runtime.IsRegistrationEmailBlacklisted(ctx, "xy@other.com"))
	priorReads := repo.reads
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() { runtime.IsRegistrationEmailBlacklisted(ctx, "ab@gmail.com") })
	}
	workers.Wait()
	require.Equal(t, priorReads, repo.reads)
	runtime.blacklist.expires = time.Time{}
	repo.failure = errors.New("storage offline")
	require.True(t, runtime.IsRegistrationEmailBlacklisted(ctx, "ab@gmail.com"))
	_, _, err = runtime.SetRegistrationEmailBlacklist(ctx, []string{})
	require.Error(t, err)
	require.True(t, runtime.IsRegistrationEmailBlacklisted(ctx, "ab@gmail.com"))
	require.Equal(t, 1, notifications)
	repo.failure = nil
	repo.writeFailure = errors.New("write failed")
	_, _, err = runtime.SetRegistrationEmailBlacklist(ctx, []string{})
	require.ErrorContains(t, err, "write failed")
	require.True(t, runtime.IsRegistrationEmailBlacklisted(ctx, "ab@gmail.com"))
	require.Equal(t, 1, notifications)
	repo.writeFailure = nil
	_, _, err = runtime.SetRegistrationEmailBlacklist(ctx, []string{})
	require.NoError(t, err)
	require.False(t, runtime.IsRegistrationEmailBlacklisted(ctx, "ab@gmail.com"))
}
