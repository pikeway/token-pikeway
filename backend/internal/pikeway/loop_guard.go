package pikeway

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// loop_guard.go holds the switch of the gateway's loop checks: replies that
// repeat themselves and repeated tool calls. It is on unless an administrator
// turns it off. Requests read a copy that is at most half a minute old; a failed
// read keeps the last known value.

// Loop guard setting and the lifetime of its copy.
const (
	LoopGuardKey        = "pikeway_loop_guard_enabled"
	loopGuardCacheTTL   = 30 * time.Second
	loopGuardReadBudget = 3 * time.Second
)

// LoopGuardView is the switch as administrators see it.
type LoopGuardView struct {
	Enabled bool `json:"enabled"` // stop looping replies and repeated tool calls
}

// LoopGuardInput changes the switch.
type LoopGuardInput struct {
	Enabled *bool `json:"enabled" binding:"required"` // new state
}

// LoopGuardService reads and changes the switch.
type LoopGuardService struct {
	store   *settings.Store
	off     atomic.Bool  // last known state
	expires atomic.Int64 // UnixNano until which off is used without a read
	mu      sync.Mutex   // one read at a time
}

// NewLoopGuardService returns the switch stored in store.
func NewLoopGuardService(store *settings.Store) *LoopGuardService {
	return &LoopGuardService{store: store}
}

// Enabled reports whether the gateway stops loops.
func (s *LoopGuardService) Enabled(ctx context.Context) bool {
	if time.Now().UnixNano() >= s.expires.Load() && s.mu.TryLock() {
		defer s.mu.Unlock()
		// The read serves other requests too and outlives a client that leaves.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loopGuardReadBudget)
		defer cancel()
		if _, err := s.read(ctx); err != nil {
			slog.Warn("loop_guard_setting_read_failed", "error", err)
			s.expires.Store(time.Now().Add(loopGuardCacheTTL).UnixNano())
		}
	}
	return !s.off.Load()
}

// View returns the stored state.
func (s *LoopGuardService) View(ctx context.Context) (LoopGuardView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(ctx)
}

// Update stores the state; this process uses it at once.
func (s *LoopGuardService) Update(ctx context.Context, enabled bool) (LoopGuardView, error) {
	session, err := s.store.Updates().Begin(ctx)
	if err != nil {
		return LoopGuardView{}, err
	}
	defer session.Close()
	err = session.Commit(settings.PreparedChange{Module: "pikeway-loop-guard", Values: map[string]string{LoopGuardKey: strconv.FormatBool(enabled)}, Apply: func(context.Context) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.keep(enabled)
		return nil
	}})
	return LoopGuardView{Enabled: enabled}, err
}

// read loads the state. The caller holds the lock.
func (s *LoopGuardService) read(ctx context.Context) (LoopGuardView, error) {
	values, err := s.store.GetMultiple(ctx, []string{LoopGuardKey})
	if err != nil {
		return LoopGuardView{}, err
	}
	enabled := values[LoopGuardKey] != "false"
	s.keep(enabled)
	return LoopGuardView{Enabled: enabled}, nil
}

// keep remembers a known state.
func (s *LoopGuardService) keep(enabled bool) {
	s.off.Store(!enabled)
	s.expires.Store(time.Now().Add(loopGuardCacheTTL).UnixNano())
}
