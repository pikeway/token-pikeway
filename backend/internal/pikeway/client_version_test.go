package pikeway

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// client_version_test.go verifies monotonic release selection, publication and settings coordination.

type clientVersionRepository struct {
	settings.Repository
	mu       sync.Mutex
	values   map[string]string
	readErr  error
	writeErr error
	writes   int
}

func (r *clientVersionRepository) GetMultiple(context.Context, []string) (map[string]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.values), r.readErr
}

func (r *clientVersionRepository) SetMultiple(_ context.Context, values map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.writeErr != nil {
		return r.writeErr
	}
	maps.Copy(r.values, values)
	r.writes++
	return nil
}

func clientVersionTestOptions() ClientVersionOptions {
	return ClientVersionOptions{
		Default: func() string { return "2.1.346" },
		Valid: func(s string) bool {
			parts := strings.Split(s, ".")
			if len(parts) != 3 {
				return false
			}
			for _, p := range parts {
				if _, err := strconv.ParseUint(p, 10, 32); err != nil {
					return false
				}
			}
			return true
		},
		Compare: func(a, b string) int {
			aa, bb := strings.Split(a, "."), strings.Split(b, ".")
			for i := range 3 {
				a, _ := strconv.Atoi(aa[i])
				b, _ := strconv.Atoi(bb[i])
				if a < b {
					return -1
				}
				if a > b {
					return 1
				}
			}
			return 0
		},
		Latest: func(context.Context) (ClientRelease, error) { return ClientRelease{Tag: "v2.1.400"}, nil },
		Recent: func(context.Context) ([]ClientRelease, error) { return nil, errors.New("offline") },
	}
}

func TestClientVersionMonotonicAndManualPriority(t *testing.T) {
	repo := &clientVersionRepository{values: map[string]string{}}
	s := NewClientVersionService(settings.New(repo), clientVersionTestOptions())
	require.NoError(t, s.Refresh(t.Context()))
	require.NoError(t, s.Sync(t.Context()))
	require.Equal(t, "2.1.400", s.Version())
	require.Equal(t, "2.1.400", repo.values[ClaudeClientSyncedKey])
	s.options.Latest = func(context.Context) (ClientRelease, error) { return ClientRelease{Tag: "v2.1.350"}, nil }
	require.NoError(t, s.Sync(t.Context()))
	require.Equal(t, 1, repo.writes)
	manual := "2.1.346"
	v, err := s.Update(t.Context(), ClientVersionInput{Manual: &manual})
	require.NoError(t, err)
	require.Equal(t, manual, v.Effective)
	require.Equal(t, "2.1.400", v.Synced)
	empty := ""
	v, err = s.Update(t.Context(), ClientVersionInput{Manual: &empty})
	require.NoError(t, err)
	require.Equal(t, "2.1.400", v.Effective)
}

func TestClientVersionFailurePreservesSnapshot(t *testing.T) {
	for _, failRead := range []bool{false, true} {
		repo := &clientVersionRepository{values: map[string]string{ClaudeClientSyncedKey: "2.1.390"}}
		s := NewClientVersionService(settings.New(repo), clientVersionTestOptions())
		require.NoError(t, s.Refresh(t.Context()))
		if failRead {
			repo.readErr = errors.New("read failed")
		} else {
			repo.writeErr = errors.New("write failed")
		}
		require.Error(t, s.Sync(t.Context()))
		require.Equal(t, "2.1.390", s.Version())
		require.Equal(t, "2.1.390", repo.values[ClaudeClientSyncedKey])
		require.Zero(t, repo.writes)
	}
}

func TestClientVersionFallbackFiltersAndDisableDuringFetch(t *testing.T) {
	repo := &clientVersionRepository{values: map[string]string{}}
	opts := clientVersionTestOptions()
	opts.Latest = func(context.Context) (ClientRelease, error) { return ClientRelease{}, errors.New("latest unavailable") }
	opts.Recent = func(context.Context) ([]ClientRelease, error) {
		return []ClientRelease{{Tag: "v2.1.400", Draft: true}, {Tag: "v2.1.399", Prerelease: true}, {Tag: "invalid"}, {Tag: "v2.1.390"}, {Tag: "v2.1.380"}}, nil
	}
	s := NewClientVersionService(settings.New(repo), opts)
	require.NoError(t, s.Sync(t.Context()))
	require.Equal(t, "2.1.390", s.Version())
	started, release := make(chan struct{}), make(chan struct{})
	s.options.Latest = func(context.Context) (ClientRelease, error) {
		close(started)
		<-release
		return ClientRelease{Tag: "v2.1.500"}, nil
	}
	done := make(chan error, 1)
	go func() { done <- s.Sync(t.Context()) }()
	<-started
	disabled := false
	_, err := s.Update(t.Context(), ClientVersionInput{AutoSync: &disabled})
	require.NoError(t, err)
	close(release)
	require.NoError(t, <-done)
	require.Equal(t, "2.1.390", repo.values[ClaudeClientSyncedKey])
	require.False(t, s.Snapshot().AutoSync)
}

func TestClientVersionLifecycleCancellationAndStoppedUpdates(t *testing.T) {
	repo := &clientVersionRepository{values: map[string]string{}}
	started := make(chan struct{})
	opts := clientVersionTestOptions()
	opts.Latest = func(ctx context.Context) (ClientRelease, error) {
		close(started)
		<-ctx.Done()
		return ClientRelease{}, ctx.Err()
	}
	opts.Recent = func(ctx context.Context) ([]ClientRelease, error) { return nil, ctx.Err() }
	s := NewClientVersionService(settings.New(repo), opts)
	require.NoError(t, s.Start(t.Context()))
	<-started
	require.Error(t, s.Start(t.Context()))
	require.NoError(t, s.Stop(t.Context()))
	require.NoError(t, s.Stop(t.Context()))
	require.Zero(t, repo.writes)
}

func TestClientVersionStartupReadFailureKeepsFallback(t *testing.T) {
	repo := &clientVersionRepository{values: map[string]string{}, readErr: errors.New("storage unavailable")}
	opts := clientVersionTestOptions()
	opts.Latest = func(context.Context) (ClientRelease, error) {
		return ClientRelease{}, errors.New("release query must not run after failed settings read")
	}
	service := NewClientVersionService(settings.New(repo), opts)
	require.NoError(t, service.Start(t.Context()))
	require.Equal(t, "2.1.346", service.Version())
	require.NoError(t, service.Stop(t.Context()))
	require.Zero(t, repo.writes)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	service = NewClientVersionService(settings.New(repo), opts)
	require.ErrorIs(t, service.Start(ctx), context.Canceled)
	require.NoError(t, service.Stop(t.Context()))
}
