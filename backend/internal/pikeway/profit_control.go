package pikeway

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// profit_control.go stores the margin each group must keep.
// gateway/requeststate/pikeway_profit.go applies it to a request.

// SettingKeyProfitControl holds {"<group id>": ProfitControlRule}; a group that
// is absent has no margin rule.
const SettingKeyProfitControl = "pikeway_group_profit_control"

const profitControlCacheTTL = 5 * time.Second

var (
	ErrProfitControlRule  = apperror.BadRequest("PROFIT_CONTROL_INVALID", "minimum margin and safety buffer must not be negative and must stay below 1 together")
	ErrProfitControlGroup = apperror.NotFound("GROUP_NOT_FOUND", "unknown group")
)

// ProfitControlRule keeps its numbers while it is switched off. Margin and
// buffer are fractions of the customer's price: 0.2 is 20 %.
type ProfitControlRule struct {
	Enabled      bool    `json:"enabled"`
	MinMargin    float64 `json:"min_margin"`
	SafetyBuffer float64 `json:"safety_buffer"`
}

// valid is false for NaN and infinities as well.
func (r ProfitControlRule) valid() bool {
	return r.MinMargin >= 0 && r.SafetyBuffer >= 0 && r.MinMargin+r.SafetyBuffer < 1
}

type profitControlGroups interface {
	GetByIDLite(ctx context.Context, id int64) (*routing.Group, error)
}

type ProfitControlService struct {
	groups   profitControlGroups
	settings Settings
	now      func() time.Time

	saveMu sync.Mutex // serializes read-modify-write of the setting
	mu     sync.Mutex
	rules  map[int64]ProfitControlRule
	loaded time.Time
}

func NewProfitControlService(groups profitControlGroups, settings Settings) *ProfitControlService {
	return &ProfitControlService{groups: groups, settings: settings, now: time.Now}
}

// Rules returns the stored rules, for the admin page.
func (s *ProfitControlService) Rules(ctx context.Context) (map[int64]ProfitControlRule, error) {
	vals, err := s.settings.GetMultiple(ctx, []string{SettingKeyProfitControl})
	if err != nil {
		return nil, fmt.Errorf("read setting: %w", err)
	}
	out := map[int64]ProfitControlRule{}
	if raw := vals[SettingKeyProfitControl]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, fmt.Errorf("parse setting: %w", err)
		}
	}
	return out, nil
}

// Deduction returns the share of the customer's price a provider may not use, and
// whether the group has the rule on. When the setting cannot be read, the last
// known rules stay in force.
func (s *ProfitControlService) Deduction(ctx context.Context, groupID int64) (float64, bool) {
	if s == nil || s.settings == nil {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if first := s.loaded.IsZero(); first || s.now().Sub(s.loaded) >= profitControlCacheTTL {
		s.loaded = s.now()
		// Later refreshes let other requests go on with the current rules.
		if !first {
			s.mu.Unlock()
		}
		// The result is shared, so one client hanging up must not fail the read.
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		rules, err := s.Rules(readCtx)
		cancel()
		if !first {
			s.mu.Lock()
		}
		if err != nil {
			slog.Error("group_profit_control_load_failed", "error", err)
		} else {
			s.rules = rules
		}
	}
	rule := s.rules[groupID]
	if !rule.Enabled || !rule.valid() {
		return 0, false
	}
	return rule.MinMargin + rule.SafetyBuffer, true
}

// SetRule changes one group, keeping the others.
func (s *ProfitControlService) SetRule(ctx context.Context, groupID int64, rule ProfitControlRule) error {
	if !rule.valid() {
		return ErrProfitControlRule
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	rules, err := s.Rules(ctx)
	if err != nil {
		return err
	}
	if rule == (ProfitControlRule{}) {
		delete(rules, groupID)
	} else {
		if group, err := s.groups.GetByIDLite(ctx, groupID); err != nil {
			return err
		} else if group == nil {
			return ErrProfitControlGroup
		}
		rules[groupID] = rule
	}
	raw, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	if err := s.settings.Set(ctx, SettingKeyProfitControl, string(raw)); err != nil {
		return fmt.Errorf("save setting: %w", err)
	}
	s.mu.Lock()
	s.rules, s.loaded = rules, s.now()
	s.mu.Unlock()
	return nil
}
