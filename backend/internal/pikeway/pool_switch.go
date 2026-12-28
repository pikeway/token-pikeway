package pikeway

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// pool_switch.go lets customers switch their own providers off and on.
//
// An administrator grants it per group (exclusive groups whose pool is visible).
// The switch lives in Extra, apart from Schedulable, which administrators and
// error handling own: a provider takes new requests only when both allow it.
// Requests already running finish.

// SettingKeyPoolStatusUserSwitchGroups holds the JSON array of group ids whose
// users may switch accounts. Missing or unparsable means none (fail closed).
const SettingKeyPoolStatusUserSwitchGroups = "pikeway_pool_status_user_switch_groups"

var (
	ErrPoolSwitchNotAllowed = errors.New("this group does not let users switch accounts")
	ErrPoolSwitchNotFound   = errors.New("account not found in this pool; refresh the page")
	ErrPoolSwitchShared     = errors.New("account is shared with another group")
)

func newPoolAccountKeySecret() []byte {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret) // never fails: crypto/rand aborts the process instead
	return secret
}

// poolAccountKey names an account to the browser without revealing its id. The
// secret lives as long as the process: after a restart an open page gets
// ErrPoolSwitchNotFound until its next refresh. (We run one instance.)
func (s *PoolStatusService) poolAccountKey(groupID, accountID int64) string {
	mac := hmac.New(sha256.New, s.keySecret)
	_, _ = fmt.Fprintf(mac, "%d:%d", groupID, accountID)
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// poolAccountShared: switching it off would take it from another group too.
func poolAccountShared(a *provider.Record, groupID int64) bool {
	for _, id := range a.GroupIDs {
		if id != groupID {
			return true
		}
	}
	return false
}

// userSwitchAllowed: the grant only counts while the group is exclusive and its
// pool is visible.
func userSwitchAllowed(g routing.Group, visible, granted map[int64]bool) bool {
	return g.IsExclusive && visible[g.ID] && granted[g.ID]
}

// SetGroupUserSwitch grants or revokes the switch for one group. Revoking puts
// every account its users had switched off back in service, since they could no
// longer do it themselves.
func (s *PoolStatusService) SetGroupUserSwitch(ctx context.Context, groupID int64, allowed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if allowed {
		groups, err := s.groups.ListActive(ctx)
		if err != nil {
			return fmt.Errorf("list groups: %w", err)
		}
		visible, ok := s.VisibleGroupIDs(ctx), false
		for _, g := range groups {
			ok = ok || (g.ID == groupID && g.IsExclusive && visible[g.ID])
		}
		if !ok {
			return ErrPoolSwitchNotAllowed
		}
	}
	if err := s.changeGroupSet(ctx, SettingKeyPoolStatusUserSwitchGroups, groupID, allowed); err != nil {
		return err
	}
	if allowed {
		return nil
	}
	return s.restoreGroup(ctx, groupID)
}

func (s *PoolStatusService) restoreGroup(ctx context.Context, groupID int64) error {
	accounts, err := s.accounts.ListAllWithFilters(ctx, "", "", "", "", groupID, "")
	if err != nil {
		return fmt.Errorf("list accounts of group %d: %w", groupID, err)
	}
	for i := range accounts {
		if !accounts[i].PikewayUserOff() {
			continue
		}
		if err := s.writeUserOff(ctx, accounts[i].ID, 0, false); err != nil {
			return err
		}
	}
	return nil
}

// RestoreAccount lets an admin undo a customer's switch.
func (s *PoolStatusService) RestoreAccount(ctx context.Context, accountID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeUserOff(ctx, accountID, 0, false)
}

// SwitchAccount turns an account of the user's own pool off or on and returns
// its id, for the audit log only.
func (s *PoolStatusService) SwitchAccount(ctx context.Context, userID, groupID int64, key string, enabled bool) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.users == nil {
		return 0, ErrPoolSwitchNotAllowed
	}
	visible, granted := s.VisibleGroupIDs(ctx), s.groupSet(ctx, SettingKeyPoolStatusUserSwitchGroups)
	groups, err := s.users.GetAvailableGroups(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("available groups: %w", err)
	}
	ok := false
	for _, g := range groups {
		ok = ok || (g.ID == groupID && userSwitchAllowed(g, visible, granted))
	}
	if !ok {
		return 0, ErrPoolSwitchNotAllowed
	}
	accounts, err := s.accounts.ListAllWithFilters(ctx, "", "", "", "", groupID, "")
	if err != nil {
		return 0, fmt.Errorf("list accounts of group %d: %w", groupID, err)
	}
	for i := range accounts {
		a := &accounts[i]
		if a.Status == provider.StatusDisabled || !hmac.Equal([]byte(s.poolAccountKey(groupID, a.ID)), []byte(key)) {
			continue
		}
		// Switching back on is harmless to the other groups.
		if !enabled && poolAccountShared(a, groupID) {
			return a.ID, ErrPoolSwitchShared
		}
		if a.PikewayUserOff() == !enabled {
			return a.ID, nil
		}
		return a.ID, s.writeUserOff(ctx, a.ID, userID, !enabled)
	}
	return 0, ErrPoolSwitchNotFound
}

func (s *PoolStatusService) writeUserOff(ctx context.Context, accountID, by int64, off bool) error {
	if s.updateExtra == nil {
		return errors.New("account store is not configured")
	}
	err := s.updateExtra(ctx, accountID, map[string]any{
		provider.PikewayUserOffExtraKey:   off,
		provider.PikewayUserOffByExtraKey: by,
		provider.PikewayUserOffAtExtraKey: s.now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("switch account %d: %w", accountID, err)
	}
	slog.Info("pool_account_switched", "account_id", accountID, "user_id", by, "off", off)
	return nil
}
