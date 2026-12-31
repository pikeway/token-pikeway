package pikeway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// client_version.go synchronizes stable client releases without changing request-time shared maps.
// Remote reads happen outside settings admission. Every write rechecks current
// settings under the shared update coordinator; failed reads or writes preserve
// the previous immutable snapshot and cannot downgrade the stored release.

const (
	ClaudeClientVersionKey  = "claude_code_client_version"
	ClaudeClientSyncedKey   = "claude_code_client_version_synced"
	ClaudeClientAutoSyncKey = "claude_code_version_auto_sync_enabled"
)

var ErrClientVersion = errors.New("invalid client version")

type ClientRelease struct {
	Tag        string
	Draft      bool
	Prerelease bool
}

type ClientVersionView struct {
	Manual    string `json:"claude_code_client_version"`
	Synced    string `json:"claude_code_client_version_synced"`
	AutoSync  bool   `json:"claude_code_version_auto_sync_enabled"`
	Effective string `json:"effective_version"`
}

type ClientVersionInput struct {
	Manual   *string `json:"claude_code_client_version"`
	AutoSync *bool   `json:"claude_code_version_auto_sync_enabled"`
}

type ClientVersionOptions struct {
	Default func() string
	Valid   func(string) bool
	Compare func(string, string) int
	Latest  func(context.Context) (ClientRelease, error)
	Recent  func(context.Context) ([]ClientRelease, error)
}

type ClientVersionService struct {
	store   *settings.Store
	options ClientVersionOptions
	value   atomic.Pointer[ClientVersionView]
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewClientVersionService(store *settings.Store, options ClientVersionOptions) *ClientVersionService {
	s := &ClientVersionService{store: store, options: options}
	s.value.Store(&ClientVersionView{AutoSync: true, Effective: options.Default()})
	return s
}

func (s *ClientVersionService) Snapshot() ClientVersionView { return *s.value.Load() }

func (s *ClientVersionService) Version() string { return s.value.Load().Effective }

func (s *ClientVersionService) read(ctx context.Context) (ClientVersionView, error) {
	values, err := s.store.GetMultiple(ctx, []string{ClaudeClientVersionKey, ClaudeClientSyncedKey, ClaudeClientAutoSyncKey})
	if err != nil {
		return ClientVersionView{}, err
	}
	v := ClientVersionView{Manual: strings.TrimSpace(values[ClaudeClientVersionKey]), Synced: strings.TrimSpace(values[ClaudeClientSyncedKey]), AutoSync: values[ClaudeClientAutoSyncKey] != "false"}
	v.Effective = s.effective(v)
	return v, nil
}

func (s *ClientVersionService) Refresh(ctx context.Context) error {
	session, err := s.store.Updates().Begin(ctx)
	if err != nil {
		return err
	}
	defer session.Close()
	v, err := s.read(session.Context())
	if err != nil {
		return err
	}
	s.value.Store(&v)
	return nil
}

func (s *ClientVersionService) Update(ctx context.Context, input ClientVersionInput) (ClientVersionView, error) {
	if input.Manual != nil {
		value := strings.TrimSpace(*input.Manual)
		if value != "" && !s.options.Valid(value) {
			return ClientVersionView{}, ErrClientVersion
		}
	}
	session, err := s.store.Updates().Begin(ctx)
	if err != nil {
		return ClientVersionView{}, err
	}
	defer session.Close()
	v, err := s.read(session.Context())
	if err != nil {
		return ClientVersionView{}, err
	}
	writes := map[string]string{}
	if input.Manual != nil {
		v.Manual = strings.TrimSpace(*input.Manual)
		writes[ClaudeClientVersionKey] = v.Manual
	}
	if input.AutoSync != nil {
		v.AutoSync = *input.AutoSync
		writes[ClaudeClientAutoSyncKey] = fmt.Sprint(v.AutoSync)
	}
	v.Effective = s.effective(v)
	if len(writes) == 0 {
		return v, nil
	}
	err = session.Commit(settings.PreparedChange{Module: "pikeway-client-version", Values: writes, Apply: func(context.Context) error { s.value.Store(&v); return nil }})
	return v, err
}

func (s *ClientVersionService) effective(v ClientVersionView) string {
	result := s.options.Default()
	if s.options.Valid(v.Synced) && s.options.Compare(v.Synced, result) > 0 {
		result = v.Synced
	}
	if s.options.Valid(v.Manual) {
		result = v.Manual
	}
	return result
}

func (s *ClientVersionService) candidate(releases []ClientRelease) string {
	best := ""
	for _, release := range releases {
		version := strings.TrimPrefix(release.Tag, "v")
		if release.Draft || release.Prerelease || !s.options.Valid(version) {
			continue
		}
		if best == "" || s.options.Compare(version, best) > 0 {
			best = version
		}
	}
	return best
}

func (s *ClientVersionService) Sync(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := s.Refresh(ctx); err != nil {
		return err
	}
	if !s.Snapshot().AutoSync {
		return nil
	}
	latest, err := s.options.Latest(ctx)
	version := s.candidate([]ClientRelease{latest})
	if err != nil || version == "" {
		recent, recentErr := s.options.Recent(ctx)
		if recentErr != nil {
			return recentErr
		}
		version = s.candidate(recent)
		if version == "" {
			return errors.New("no supported stable client release")
		}
	}
	session, err := s.store.Updates().Begin(ctx)
	if err != nil {
		return err
	}
	defer session.Close()
	v, err := s.read(session.Context())
	if err != nil {
		return err
	}
	if !v.AutoSync {
		return nil
	}
	if s.options.Valid(v.Synced) && s.options.Compare(version, v.Synced) <= 0 {
		return nil
	}
	if s.options.Compare(version, s.options.Default()) < 0 {
		return nil
	}
	v.Synced = version
	v.Effective = s.effective(v)
	return session.Commit(settings.PreparedChange{Module: "pikeway-client-version-sync", Values: map[string]string{ClaudeClientSyncedKey: version}, Apply: func(context.Context) error { s.value.Store(&v); return nil }})
}

func (s *ClientVersionService) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return errors.New("client version service already started")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.Refresh(ctx); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("client_version_startup_refresh_failed", "error", err)
	}
	run, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan struct{})

	go func() {
		defer close(s.done)
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			if err := s.Sync(run); err != nil && run.Err() == nil {
				slog.Warn("client_version_sync_failed", "error", err)
			}
			select {
			case <-run.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

func (s *ClientVersionService) Stop(ctx context.Context) error {
	s.mu.Lock()
	if s.cancel == nil {
		s.mu.Unlock()
		return nil
	}
	s.cancel()
	done := s.done
	s.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
