package pikeway

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// claude_plan.go records which plan a Claude OAuth provider is on. TokenRouter
// does not. It is read from the account's own OAuth profile once a day and kept
// in Extra, so the provider list and the pool page can show it.

const (
	claudePlanPollInterval = 2 * time.Minute // how soon a new account gets its plan
	claudePlanMaxAge       = 24 * time.Hour
	claudePlanRetryAfter   = time.Hour
)

type claudePlanAccounts interface {
	ListByPlatform(ctx context.Context, platform string) ([]provider.Record, error)
	UpdateExtra(ctx context.Context, id int64, updates map[string]any) error
}

type ClaudePlanSync struct {
	accounts claudePlanAccounts
	fetch    func(ctx context.Context, p *provider.Record) (orgType, tier string, err error)
	now      func() time.Time
	failed   map[int64]time.Time // last failure; only the loop touches it
	cancel   context.CancelFunc
	done     sync.WaitGroup
}

// NewClaudePlanSync builds the sync; fetch asks the vendor for one provider.
func NewClaudePlanSync(accounts claudePlanAccounts, fetch func(ctx context.Context, p *provider.Record) (orgType, tier string, err error)) *ClaudePlanSync {
	return &ClaudePlanSync{accounts: accounts, fetch: fetch, now: time.Now, failed: map[int64]time.Time{}}
}

// Start runs the sync until Stop.
func (s *ClaudePlanSync) Start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done.Go(func() {
		tick := time.NewTicker(claudePlanPollInterval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.runOnce(ctx)
			}
		}
	})
	return nil
}

// Stop cancels a running round and waits for it.
func (s *ClaudePlanSync) Stop(ctx context.Context) error {
	if s.cancel == nil {
		return nil
	}
	s.cancel()
	done := make(chan struct{})
	go func() { s.done.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runOnce refreshes every account whose plan is missing or a day old.
func (s *ClaudePlanSync) runOnce(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("claude_plan_sync_panic", "panic", r)
		}
	}()
	accounts, err := s.accounts.ListByPlatform(ctx, capability.PlatformAnthropic)
	if err != nil {
		slog.Warn("claude_plan_list_failed", "error", err)
		return
	}
	for i := range accounts {
		a := &accounts[i]
		if ctx.Err() != nil {
			return
		}
		if !s.due(a) {
			continue
		}
		orgType, tier, err := s.fetch(ctx, a)
		if err == nil {
			err = s.accounts.UpdateExtra(ctx, a.ID, map[string]any{
				provider.PikewayClaudePlanExtraKey:     claudePlanName(orgType, tier),
				provider.PikewayClaudePlanTierExtraKey: tier,
				provider.PikewayClaudePlanAtExtraKey:   s.now().UTC().Format(time.RFC3339),
			})
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.failed[a.ID] = s.now()
			slog.Warn("claude_plan_sync_failed", "account_id", a.ID, "error", err)
			continue
		}
		delete(s.failed, a.ID)
		slog.Info("claude_plan_synced", "account_id", a.ID, "organization_type", orgType, "rate_limit_tier", tier)
	}
}

func (s *ClaudePlanSync) due(a *provider.Record) bool {
	// Only OAuth accounts with the profile scope can read the profile.
	if a.Type != capability.ProviderTypeOAuth || a.Status != provider.StatusActive {
		return false
	}
	hasScope := false
	for _, scope := range strings.Fields(a.GetCredential("scope")) {
		hasScope = hasScope || scope == "user:profile"
	}
	if !hasScope {
		return false
	}
	now := s.now()
	if at, ok := s.failed[a.ID]; ok && now.Sub(at) < claudePlanRetryAfter {
		return false
	}
	checked, err := time.Parse(time.RFC3339, a.GetExtraString(provider.PikewayClaudePlanAtExtraKey))
	return err != nil || now.Sub(checked) >= claudePlanMaxAge
}

// claudePlanName turns Anthropic's organization_type and rate_limit_tier into
// the name customers know. On 2026-10-30 Max 20x became Ultra and Max 5x
// became Max; the API kept the old identifiers. Unknown types are shown raw
// rather than guessed.
func claudePlanName(orgType, tier string) string {
	switch orgType {
	case "claude_max":
		if strings.HasSuffix(tier, "max_20x") {
			return "Ultra"
		}
		return "Max"
	case "claude_ultra":
		return "Ultra"
	case "claude_pro":
		return "Pro"
	case "claude_team":
		return "Team"
	case "claude_enterprise":
		return "Enterprise"
	case "claude_free":
		return "Free"
	default:
		return strings.TrimPrefix(orgType, "claude_")
	}
}

// poolAccountPlan is the plan shown to users; "" when unknown.
func poolAccountPlan(a *provider.Record) string {
	if a.Type != capability.ProviderTypeOAuth && a.Type != capability.ProviderTypeSetupToken {
		return ""
	}
	switch a.Platform {
	case capability.PlatformAnthropic:
		return a.GetExtraString(provider.PikewayClaudePlanExtraKey)
	case capability.PlatformGrok:
		if tier := strings.TrimSpace(a.GetCredential("subscription_tier")); tier != "" {
			return tier
		}
	}
	return strings.TrimSpace(a.GetCredential("plan_type"))
}
