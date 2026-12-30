package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_registration_email_blacklist.go validates exact mailbox lists and caches their
// alias identities. Saving only changes registration policy, never account state.

const (
	SettingKeyRegistrationEmailBlacklist      = "registration_email_blacklist"
	MaxRegistrationEmailBlacklistSize         = 20000
	pikewayRegistrationEmailBlacklistTTL      = 60 * time.Second
	pikewayRegistrationEmailBlacklistErrorTTL = 5 * time.Second
)

var ErrEmailBlocked = apperror.BadRequest("EMAIL_BLOCKED", "this email address is not allowed")

type pikewayRegistrationEmailBlacklistCache struct {
	mu         sync.Mutex
	identities map[string]struct{}
	expires    time.Time
}

// RegistrationEmailBlacklistSettings separates list management from account mutations.
type RegistrationEmailBlacklistSettings interface {
	GetRegistrationEmailBlacklist(context.Context) ([]string, error)
	SetRegistrationEmailBlacklist(context.Context, []string) ([]string, []string, error)
}

// NormalizeRegistrationEmailBlacklistEntry accepts complete mailbox addresses only.
func NormalizeRegistrationEmailBlacklistEntry(raw string) (string, bool) {
	local, domain, ok := SplitEmailForPolicy(raw)
	if !ok || len(local) > 64 || !IsValidRegistrationEmailDomain(domain) {
		return "", false
	}
	for _, r := range local {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", false
		}
	}
	email := local + "@" + domain
	return email, len(email) <= 254
}

// NormalizeRegistrationEmailBlacklist rejects invalid updates as a whole and preserves order.
func NormalizeRegistrationEmailBlacklist(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		if strings.TrimSpace(item) == "" {
			continue
		}
		email, ok := NormalizeRegistrationEmailBlacklistEntry(item)
		if !ok {
			return nil, apperror.BadRequest("EMAIL_BLACKLIST_INVALID_ENTRY", "invalid email address in blacklist")
		}
		if _, duplicate := seen[email]; duplicate {
			continue
		}
		seen[email] = struct{}{}
		out = append(out, email)
	}
	if len(out) > MaxRegistrationEmailBlacklistSize {
		return nil, apperror.BadRequest("EMAIL_BLACKLIST_TOO_LARGE", "email blacklist is too large").WithMetadata(map[string]string{"max": strconv.Itoa(MaxRegistrationEmailBlacklistSize)})
	}
	return out, nil
}

// ParseRegistrationEmailBlacklist retains usable entries from persisted JSON.
func ParseRegistrationEmailBlacklist(raw string) []string {
	var items []string
	if json.Unmarshal([]byte(raw), &items) != nil {
		return []string{}
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		email, ok := NormalizeRegistrationEmailBlacklistEntry(item)
		if !ok {
			continue
		}
		if _, duplicate := seen[email]; duplicate {
			continue
		}
		seen[email] = struct{}{}
		out = append(out, email)
	}
	return out
}

// RegistrationEmailBlacklistIdentities uses the same alias rules as mailbox ownership.
func RegistrationEmailBlacklistIdentities(emails []string) map[string]struct{} {
	identities := make(map[string]struct{}, len(emails))
	for _, email := range emails {
		identities[NormalizeEmailForAliasDedup(email)] = struct{}{}
	}
	return identities
}

// GetRegistrationEmailBlacklist returns the private administrator list.
func (s *RuntimeSettings) GetRegistrationEmailBlacklist(ctx context.Context) ([]string, error) {
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyRegistrationEmailBlacklist)
	if errors.Is(err, settings.ErrSettingNotFound) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get registration email blacklist: %w", err)
	}
	return ParseRegistrationEmailBlacklist(raw), nil
}

// SetRegistrationEmailBlacklist persists one dedicated key under the shared settings
// coordinator before publishing its cache and notifications. It never disables users.
func (s *RuntimeSettings) SetRegistrationEmailBlacklist(ctx context.Context, emails []string) ([]string, []string, error) {
	normalized, err := NormalizeRegistrationEmailBlacklist(emails)
	if err != nil {
		return nil, nil, err
	}
	store, ok := s.settingRepo.(*settings.Store)
	if !ok {
		return nil, nil, ErrServiceUnavailable
	}
	session, err := store.Updates().Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer session.Close()
	previous, err := s.GetRegistrationEmailBlacklist(session.Context())
	if err != nil {
		return nil, nil, err
	}
	previousSet := make(map[string]struct{}, len(previous))
	for _, email := range previous {
		previousSet[email] = struct{}{}
	}
	added := make([]string, 0)
	for _, email := range normalized {
		if _, exists := previousSet[email]; !exists {
			added = append(added, email)
		}
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return nil, nil, err
	}
	err = session.Commit(settings.PreparedChange{
		Module: "identity",
		Values: map[string]string{SettingKeyRegistrationEmailBlacklist: string(raw)},
		Apply: func(context.Context) error {
			s.blacklist.mu.Lock()
			s.blacklist.identities = RegistrationEmailBlacklistIdentities(normalized)
			s.blacklist.expires = time.Now().Add(pikewayRegistrationEmailBlacklistTTL)
			s.blacklist.mu.Unlock()
			store.NotifyUpdated()
			return nil
		},
	})
	if err != nil {
		return nil, nil, err
	}
	return normalized, added, nil
}

// IsRegistrationEmailBlacklisted caches alias identities for sixty seconds. A
// failed reload retains the last known list and retries after five seconds.
func (s *RuntimeSettings) IsRegistrationEmailBlacklisted(ctx context.Context, email string) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	s.blacklist.mu.Lock()
	defer s.blacklist.mu.Unlock()
	if time.Now().After(s.blacklist.expires) {
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		emails, err := s.GetRegistrationEmailBlacklist(dbCtx)
		if err != nil {
			slog.Warn("failed to reload registration email blacklist", "error", err)
			s.blacklist.expires = time.Now().Add(pikewayRegistrationEmailBlacklistErrorTTL)
		} else {
			s.blacklist.identities = RegistrationEmailBlacklistIdentities(emails)
			s.blacklist.expires = time.Now().Add(pikewayRegistrationEmailBlacklistTTL)
		}
	}
	_, hit := s.blacklist.identities[NormalizeEmailForAliasDedup(email)]
	return hit
}

// AuthValidateRegistrationEmailBlacklist applies only to account creation and
// mailbox challenges/binding; existing OAuth login follows current account state.
// @project-doc docs/domains/identity_and_tenancy.md#registration_email_blacklist
func (s *AuthService) AuthValidateRegistrationEmailBlacklist(ctx context.Context, email string) error {
	if s == nil {
		return nil
	}
	policy, ok := s.Settings.(interface {
		IsRegistrationEmailBlacklisted(context.Context, string) bool
	})
	if ok && policy.IsRegistrationEmailBlacklisted(ctx, email) {
		return ErrEmailBlocked
	}
	return nil
}

// pikewayValidateRegistrationEmailSuffix preserves the upstream suffix gate for existing OAuth accounts.
func (s *AuthService) pikewayValidateRegistrationEmailSuffix(ctx context.Context, email string) error {
	if s.Settings == nil {
		return nil
	}
	whitelist := s.Settings.GetRegistrationEmailSuffixWhitelist(ctx)
	if !IsRegistrationEmailSuffixAllowed(email, whitelist) {
		return AuthBuildEmailSuffixNotAllowedError(whitelist)
	}
	return nil
}
