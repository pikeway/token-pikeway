package pikeway

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/idempotency"
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// claude_reset.go reads the limit resets that belong to a Claude plan. It is
// ported from Sub2API, together with claude_reset_redeem.go.

var claudeResetGrantIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,40}$`)

const claudeResetUsagePath = "/api/oauth/usage?cedar_ember=1&skip_spend=1"

// ClaudeResetCredit is deliberately free of upstream grant and organization IDs.
type ClaudeResetCredit struct {
	Label            string             `json:"label"`
	ResetsLeft       int                `json:"resets_left"`
	StartsAt         *time.Time         `json:"starts_at,omitempty"`
	ExpiresAt        *time.Time         `json:"expires_at,omitempty"`
	Clears           []string           `json:"clears"`
	PercentUsed      map[string]float64 `json:"percent_used"`
	Blocking         []string           `json:"blocking"`
	UseRequiresLimit bool               `json:"use_requires_limit"`
	Redeemable       bool               `json:"redeemable"`
}

type ClaudeResetCredits struct {
	Eligible       bool                `json:"eligible"`
	AvailableCount int                 `json:"available_count"`
	Credits        []ClaudeResetCredit `json:"credits"`
	CooldownUntil  *time.Time          `json:"cooldown_until,omitempty"`
	WeeklyResetsAt *time.Time          `json:"weekly_resets_at,omitempty"`
	FetchedAt      time.Time           `json:"fetched_at"`
}

type claudeResetGrant struct {
	ID               string             `json:"id"`
	Label            string             `json:"label"`
	ResetsLeft       int                `json:"resets_left"`
	StartsAt         *time.Time         `json:"starts_at"`
	EndsAt           *time.Time         `json:"ends_at"`
	Clears           []string           `json:"clears"`
	Paused           bool               `json:"paused"`
	UsableNow        bool               `json:"usable_now"`
	UseRequiresLimit *bool              `json:"use_requires_limit"`
	PercentUsed      map[string]float64 `json:"percent_used"`
	Blocking         []string           `json:"blocking"`
}
type claudeResetBlock struct {
	Eligible       bool               `json:"eligible"`
	AtLimit        bool               `json:"at_limit"`
	Grants         []claudeResetGrant `json:"grants"`
	NextGrantID    string             `json:"next_grant_id"`
	CooldownUntil  *time.Time         `json:"cooldown_until"`
	WeeklyResetsAt *time.Time         `json:"weekly_resets_at"`
}

type claudeResetProviders interface {
	GetByID(ctx context.Context, id int64) (*provider.Record, error)
}

// claudeResetLocks serializes redemptions across instances.
type claudeResetLocks interface {
	TryAcquireLeaderLock(ctx context.Context, key, owner string, ttl time.Duration) (bool, error)
	ReleaseLeaderLock(ctx context.Context, key, owner string) error
}

// ClaudeResetSender sends one request to Anthropic with the provider's own token
// and proxy. body is empty for a GET. An error means the outcome is unknown.
type ClaudeResetSender func(ctx context.Context, token, proxy, path string, body []byte) (status int, reply []byte, err error)

// ClaudeResetService shows and redeems the limit resets a Claude plan includes.
type ClaudeResetService struct {
	providers claudeResetProviders
	token     func(context.Context, *provider.Record) (string, error)
	send      ClaudeResetSender
	now       func() time.Time

	// Redemption only; none of them fails open.
	idempotency *idempotency.IdempotencyCoordinator
	records     idempotency.IdempotencyRepository
	locks       claudeResetLocks
}

// NewClaudeResetService builds the service; records is the store behind coordinator.
func NewClaudeResetService(
	providers claudeResetProviders, token func(context.Context, *provider.Record) (string, error), send ClaudeResetSender,
	coordinator *idempotency.IdempotencyCoordinator, records idempotency.IdempotencyRepository, locks claudeResetLocks,
) *ClaudeResetService {
	return &ClaudeResetService{providers: providers, token: token, send: send, now: time.Now, idempotency: coordinator, records: records, locks: locks}
}

// access returns the token and proxy of a Claude OAuth provider.
func (s *ClaudeResetService) access(ctx context.Context, id int64) (token, proxy string, err error) {
	p, err := s.providers.GetByID(ctx, id)
	if err != nil {
		return "", "", err
	}
	if p == nil || p.Platform != capability.PlatformAnthropic || p.Type != capability.ProviderTypeOAuth {
		return "", "", apperror.BadRequest("CLAUDE_RESET_OAUTH_REQUIRED", "Claude OAuth account required")
	}
	if !slices.Contains(strings.Fields(p.GetCredential("scope")), "user:profile") {
		return "", "", apperror.BadRequest("CLAUDE_RESET_PROFILE_SCOPE_REQUIRED", "user:profile scope required")
	}
	if p.ProxyID != nil {
		if p.Proxy == nil { // never fall back to this server's address
			return "", "", apperror.ServiceUnavailable("CLAUDE_RESET_PROXY_UNAVAILABLE", "account proxy unavailable")
		}
		proxy = p.Proxy.URL()
	}
	token, err = s.token(ctx, p)
	if err != nil || strings.TrimSpace(token) == "" {
		return "", "", apperror.ServiceUnavailable("CLAUDE_RESET_TOKEN_UNAVAILABLE", "OAuth token unavailable")
	}
	return token, proxy, nil
}

// Query reads the credits; it never consumes one.
func (s *ClaudeResetService) Query(ctx context.Context, id int64) (*ClaudeResetCredits, error) {
	token, proxy, err := s.access(ctx, id)
	if err != nil {
		return nil, err
	}
	block, err := s.fetchBlock(ctx, token, proxy)
	if err != nil {
		return nil, err
	}
	return projectClaudeResetCredits(block, s.now()), nil
}

// fetchBlock returns the raw cedar_ember block (nil when absent). It carries grant
// IDs, so it must never leave the service.
func (s *ClaudeResetService) fetchBlock(ctx context.Context, token, proxy string) (*claudeResetBlock, error) {
	status, reply, err := s.send(ctx, token, proxy, claudeResetUsagePath, nil)
	if err != nil {
		return nil, apperror.ServiceUnavailable("CLAUDE_RESET_QUERY_FAILED", "reset status request failed")
	}
	if status != 200 {
		return nil, apperror.New(502, "CLAUDE_RESET_QUERY_FAILED", fmt.Sprintf("reset status upstream HTTP %d", status))
	}
	var envelope map[string]json.RawMessage
	if err = json.Unmarshal(reply, &envelope); err != nil || envelope == nil {
		return nil, apperror.New(502, "CLAUDE_RESET_STATUS_INVALID", "invalid reset status")
	}
	if _, ok := envelope["error"]; ok {
		return nil, apperror.New(502, "CLAUDE_RESET_STATUS_INVALID", "invalid reset status")
	}
	var block *claudeResetBlock
	raw, present := envelope["cedar_ember"]
	if present && string(raw) != "null" {
		if err = json.Unmarshal(raw, &block); err != nil || block == nil || block.Grants == nil {
			return nil, apperror.New(502, "CLAUDE_RESET_STATUS_INVALID", "invalid reset grants")
		}
	}
	return block, nil
}

func projectClaudeResetCredits(b *claudeResetBlock, now time.Time) *ClaudeResetCredits {
	r := &ClaudeResetCredits{Credits: []ClaudeResetCredit{}, FetchedAt: now.UTC()}
	if b == nil {
		return r
	}
	r.Eligible = b.Eligible
	if b.CooldownUntil != nil && now.Before(*b.CooldownUntil) {
		r.CooldownUntil = b.CooldownUntil
	}
	r.WeeklyResetsAt = b.WeeklyResetsAt
	for _, g := range b.Grants {
		if !claudeResetGrantHeld(g, now) {
			continue
		}
		requires := g.UseRequiresLimit == nil || *g.UseRequiresLimit
		usable := claudeResetGrantRedeemable(b, g, now)
		used := map[string]float64{}
		for k, v := range g.PercentUsed {
			if v >= 0 && v <= 100 {
				used[k] = v
			}
		}
		r.Credits = append(r.Credits, ClaudeResetCredit{Label: g.Label, ResetsLeft: g.ResetsLeft, StartsAt: g.StartsAt, ExpiresAt: g.EndsAt, Clears: g.Clears, PercentUsed: used, Blocking: g.Blocking, UseRequiresLimit: requires, Redeemable: usable})
		if usable {
			r.AvailableCount += g.ResetsLeft
		}
	}
	return r
}

// claudeResetGrantHeld reports whether a grant is a live, well-formed credit.
func claudeResetGrantHeld(g claudeResetGrant, now time.Time) bool {
	return claudeResetGrantIDPattern.MatchString(g.ID) && len(g.Clears) > 0 && g.ResetsLeft > 0 && !g.Paused &&
		(g.StartsAt == nil || !now.Before(*g.StartsAt)) && (g.EndsAt == nil || now.Before(*g.EndsAt))
}

// claudeResetGrantRedeemable is the single gate shared by the query projection and
// redemption: only the upstream next grant, usable now, unblocked, outside cooldown,
// and with its at-limit requirement satisfied.
func claudeResetGrantRedeemable(b *claudeResetBlock, g claudeResetGrant, now time.Time) bool {
	if b == nil || !claudeResetGrantHeld(g, now) {
		return false
	}
	requires := g.UseRequiresLimit == nil || *g.UseRequiresLimit
	return b.Eligible && g.UsableNow && g.ID == b.NextGrantID && (!requires || b.AtLimit) && len(g.Blocking) == 0 &&
		(b.CooldownUntil == nil || !now.Before(*b.CooldownUntil))
}
