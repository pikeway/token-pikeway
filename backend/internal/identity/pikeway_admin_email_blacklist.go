package identity

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_admin_email_blacklist.go separates list persistence, matching previews and
// explicit account disabling. Each mutation rechecks account eligibility in storage.

type UserEmailBlacklistRepository interface {
	// ListActiveUsersByEmailAliasProbeKeys returns broad candidates for Go alias rechecking.
	ListActiveUsersByEmailAliasProbeKeys(context.Context, []string) ([]User, error)
	// BatchDisableUsers atomically disables ordinary users and revokes their MCP credentials.
	BatchDisableUsers(context.Context, []int64) ([]int64, error)
}

// GetRegistrationEmailBlacklist reads the private list without loading it into composite settings.
func (s *UserAdmin) GetRegistrationEmailBlacklist(ctx context.Context) ([]string, error) {
	policy, ok := s.Settings.(RegistrationEmailBlacklistSettings)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return policy.GetRegistrationEmailBlacklist(ctx)
}

// SetRegistrationEmailBlacklist changes only the dedicated registration setting.
func (s *UserAdmin) SetRegistrationEmailBlacklist(ctx context.Context, emails []string) ([]string, []string, error) {
	policy, ok := s.Settings.(RegistrationEmailBlacklistSettings)
	if !ok {
		return nil, nil, ErrServiceUnavailable
	}
	return policy.SetRegistrationEmailBlacklist(ctx, emails)
}

// FindActiveUsersByBlacklistedEmails previews eligible ordinary users matching
// supplied complete addresses, then rechecks broad SQL candidates by alias identity.
func (s *UserAdmin) FindActiveUsersByBlacklistedEmails(ctx context.Context, emails []string) ([]User, error) {
	normalized, err := NormalizeRegistrationEmailBlacklist(emails)
	if err != nil {
		return nil, err
	}
	repo, ok := s.Users.(UserEmailBlacklistRepository)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	identities := RegistrationEmailBlacklistIdentities(normalized)
	keys := make([]string, 0, len(normalized)*2)
	seen := make(map[string]struct{})
	for _, email := range normalized {
		for _, probe := range EmailAliasDedupProbes(email) {
			key := probe.Local + "@" + probe.Domain
			if _, duplicate := seen[key]; !duplicate {
				seen[key] = struct{}{}
				keys = append(keys, key)
			}
		}
	}
	candidates, err := repo.ListActiveUsersByEmailAliasProbeKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	matched := make([]User, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Role == RoleAdmin || candidate.Status != StatusActive {
			continue
		}
		if _, hit := identities[NormalizeEmailForAliasDedup(candidate.Email)]; hit {
			matched = append(matched, candidate)
		}
	}
	return matched, nil
}

// BatchDisableUsers requires a separate explicit request. Storage skips current
// administrators, deleted and disabled accounts before revocation and commit.
func (s *UserAdmin) BatchDisableUsers(ctx context.Context, userIDs []int64) (int, error) {
	cleaned := make([]int64, 0, len(userIDs))
	seen := make(map[int64]struct{}, len(userIDs))
	for _, id := range userIDs {
		if id <= 0 {
			continue
		}
		if _, duplicate := seen[id]; !duplicate {
			seen[id] = struct{}{}
			cleaned = append(cleaned, id)
		}
	}
	if len(cleaned) > MaxRegistrationEmailBlacklistSize {
		return 0, apperror.BadRequest("INVALID_INPUT", "too many user IDs")
	}
	if len(cleaned) == 0 {
		return 0, nil
	}
	repo, ok := s.Users.(UserEmailBlacklistRepository)
	if !ok {
		return 0, ErrServiceUnavailable
	}
	disabled, err := repo.BatchDisableUsers(ctx, cleaned)
	if err != nil {
		return 0, err
	}
	if s.Invalidator != nil {
		for _, id := range disabled {
			s.Invalidator.InvalidateAuthCacheByUserID(context.WithoutCancel(ctx), id)
		}
	}
	s.Observer.Printf("service.admin", "audit: batch disable users requested=%d disabled=%d", len(cleaned), len(disabled))
	return len(disabled), nil
}
