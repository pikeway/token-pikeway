package pikeway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// antigravity_gate.go stores which groups accept only the official Antigravity
// client. gateway/httpapi/pikeway_antigravity_gate.go applies the mode and
// gateway/clientmeta/pikeway_antigravity.go recognizes the client.

// SettingKeyAntigravityClientGate holds {"<group id>": "log"|"block"}; a group
// that is absent is not gated.
const SettingKeyAntigravityClientGate = "pikeway_antigravity_client_gate"

const (
	AntigravityGateOff   = "off"
	AntigravityGateLog   = "log"   // let everything through, log what would be refused
	AntigravityGateBlock = "block" // refuse with 403
)

const antigravityGateCacheTTL = 5 * time.Second

var (
	ErrAntigravityGateMode  = errors.New("mode must be off, log or block")
	ErrAntigravityGateGroup = errors.New("unknown or inactive group")
)

type antigravityGateGroups interface {
	ListActive(ctx context.Context) ([]routing.Group, error)
}

type AntigravityGateService struct {
	groups   antigravityGateGroups
	settings Settings
	now      func() time.Time

	saveMu sync.Mutex // serializes read-modify-write of the setting
	mu     sync.Mutex
	modes  map[int64]string
	loaded time.Time
}

func NewAntigravityGateService(groups antigravityGateGroups, settings Settings) *AntigravityGateService {
	return &AntigravityGateService{groups: groups, settings: settings, now: time.Now}
}

func (s *AntigravityGateService) read(ctx context.Context) (map[int64]string, error) {
	vals, err := s.settings.GetMultiple(ctx, []string{SettingKeyAntigravityClientGate})
	if err != nil {
		return nil, fmt.Errorf("read setting: %w", err)
	}
	out := map[int64]string{}
	raw := vals[SettingKeyAntigravityClientGate]
	if raw == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("parse setting: %w", err)
	}
	return out, nil
}

// Mode returns the group's gate mode. When the setting cannot be read, the last
// known modes stay in force.
func (s *AntigravityGateService) Mode(ctx context.Context, groupID int64) string {
	if s == nil || s.settings == nil {
		return AntigravityGateOff
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if first := s.loaded.IsZero(); first || s.now().Sub(s.loaded) >= antigravityGateCacheTTL {
		s.loaded = s.now()
		// Later refreshes let other requests go on with the current modes.
		if !first {
			s.mu.Unlock()
		}
		// The result is shared, so one client hanging up must not fail the read.
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		modes, err := s.read(readCtx)
		cancel()
		if !first {
			s.mu.Lock()
		}
		if err != nil {
			slog.Error("antigravity_client_gate_load_failed", "error", err)
		} else {
			s.modes = modes
		}
	}
	switch m := s.modes[groupID]; m {
	case AntigravityGateLog, AntigravityGateBlock:
		return m
	}
	return AntigravityGateOff
}

// Modes returns the stored modes, for the admin page.
func (s *AntigravityGateService) Modes(ctx context.Context) (map[int64]string, error) {
	return s.read(ctx)
}

// SetMode changes one group, keeping the others.
func (s *AntigravityGateService) SetMode(ctx context.Context, groupID int64, mode string) error {
	switch mode {
	case AntigravityGateOff, AntigravityGateLog, AntigravityGateBlock:
	default:
		return ErrAntigravityGateMode
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	modes, err := s.read(ctx)
	if err != nil {
		return err
	}
	if mode == AntigravityGateOff {
		delete(modes, groupID)
	} else {
		groups, err := s.groups.ListActive(ctx)
		if err != nil {
			return fmt.Errorf("list groups: %w", err)
		}
		found := false
		for _, g := range groups {
			found = found || g.ID == groupID
		}
		if !found {
			return ErrAntigravityGateGroup
		}
		modes[groupID] = mode
	}
	raw, err := json.Marshal(modes)
	if err != nil {
		return err
	}
	if err := s.settings.Set(ctx, SettingKeyAntigravityClientGate, string(raw)); err != nil {
		return fmt.Errorf("save setting: %w", err)
	}
	s.mu.Lock()
	s.modes, s.loaded = modes, s.now()
	s.mu.Unlock()
	return nil
}
