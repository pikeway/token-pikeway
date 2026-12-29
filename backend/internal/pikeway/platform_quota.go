package pikeway

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/pkg/timezone"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// platform_quota.go limits what one user may spend per provider platform and
// day, week or month. gateway/requeststate/pikeway_quota.go applies it.

const (
	platformQuotaLimitsTTL = 5 * time.Second
	platformQuotaSpentTTL  = 5 * time.Second
	platformQuotaTimeout   = 3 * time.Second
	platformQuotaMaxUSD    = 1e9
)

var (
	ErrPlatformQuotaInvalid = apperror.BadRequest("PLATFORM_QUOTA_INVALID", "unknown platform, or a limit below 0")
	ErrPlatformQuotaUser    = apperror.NotFound("USER_NOT_FOUND", "user not found")
)

// PlatformQuota holds limits in USD: nil means none, 0 blocks the platform.
type PlatformQuota struct {
	Daily   *float64 `json:"daily_limit_usd"`
	Weekly  *float64 `json:"weekly_limit_usd"`
	Monthly *float64 `json:"monthly_limit_usd"`
}

// PlatformSpend is what the user was charged in the current windows.
type PlatformSpend struct {
	Daily   float64 `json:"daily_usage_usd"`
	Weekly  float64 `json:"weekly_usage_usd"`
	Monthly float64 `json:"monthly_usage_usd"`
}

type PlatformQuotaStore interface {
	Limits(ctx context.Context) (map[int64]map[string]PlatformQuota, error)
	Replace(ctx context.Context, user int64, limits map[string]PlatformQuota) error
	Spent(ctx context.Context, user int64, day, week, month time.Time) (map[string]PlatformSpend, error)
}

type platformSpent struct {
	at      time.Time
	day     time.Time
	amounts map[string]PlatformSpend
}

type PlatformQuotaService struct {
	store    PlatformQuotaStore
	calendar timezone.Calendar
	now      func() time.Time
	flight   singleflight.Group

	mu       sync.Mutex
	limits   map[int64]map[string]PlatformQuota
	limitsAt time.Time
	spent    map[int64]platformSpent
}

// PlatformQuotaView is one platform on the administrator's page.
type PlatformQuotaView struct {
	Platform string `json:"platform"`
	PlatformQuota
	PlatformSpend
}

func (q PlatformQuota) empty() bool { return q.Daily == nil && q.Weekly == nil && q.Monthly == nil }

func NewPlatformQuotaService(store PlatformQuotaStore) *PlatformQuotaService {
	return &PlatformQuotaService{store: store, calendar: timezone.NewCalendar(time.Local), now: time.Now, spent: map[int64]platformSpent{}}
}

// Blocked returns the platforms the user may not use now, each with the window
// that is used up: "daily", "weekly" or "monthly". Charges appear a few seconds
// after a request ends, so running requests can go slightly over a limit.
// @project-doc docs/domains/routing_and_billing.md#user_platform_spending_limits
func (s *PlatformQuotaService) Blocked(ctx context.Context, user int64) map[string]string {
	if s == nil || user <= 0 {
		return nil
	}
	limits := s.currentLimits(ctx)[user]
	if len(limits) == 0 {
		return nil
	}
	spent := s.currentSpent(ctx, user)
	out := map[string]string{}
	for platform, limit := range limits {
		used := spent[platform]
		switch {
		case limit.Monthly != nil && used.Monthly >= *limit.Monthly:
			out[platform] = "monthly"
		case limit.Weekly != nil && used.Weekly >= *limit.Weekly:
			out[platform] = "weekly"
		case limit.Daily != nil && used.Daily >= *limit.Daily:
			out[platform] = "daily"
		}
	}
	return out
}

// currentLimits keeps the last known limits while the database cannot be read.
func (s *PlatformQuotaService) currentLimits(ctx context.Context) map[int64]map[string]PlatformQuota {
	s.mu.Lock()
	known, fresh := s.limits, !s.limitsAt.IsZero() && s.now().Sub(s.limitsAt) < platformQuotaLimitsTTL
	s.mu.Unlock()
	if fresh {
		return known
	}
	// The result is shared, so one client hanging up must not fail the read.
	value, err, _ := s.flight.Do("limits", func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), platformQuotaTimeout)
		defer cancel()
		limits, err := s.store.Limits(ctx)
		if err == nil {
			s.mu.Lock()
			s.limits, s.limitsAt = limits, s.now()
			s.mu.Unlock()
		}
		return limits, err
	})
	if err != nil {
		slog.Error("platform_quota_limits_failed", "error", err)
		return known
	}
	limits, _ := value.(map[int64]map[string]PlatformQuota)
	return limits
}

func (s *PlatformQuotaService) windows() (day, week, month time.Time) {
	now := s.now()
	return s.calendar.StartOfDay(now), s.calendar.StartOfWeek(now), s.calendar.StartOfMonth(now)
}

func (s *PlatformQuotaService) currentSpent(ctx context.Context, user int64) map[string]PlatformSpend {
	day, week, month := s.windows()
	s.mu.Lock()
	known := s.spent[user]
	s.mu.Unlock()
	if !known.day.Equal(day) {
		known = platformSpent{} // a new day started; older sums would block wrongly
	}
	if known.amounts != nil && s.now().Sub(known.at) < platformQuotaSpentTTL {
		return known.amounts
	}
	value, err, _ := s.flight.Do(fmt.Sprint("spent:", user, day.Unix()), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), platformQuotaTimeout)
		defer cancel()
		amounts, err := s.store.Spent(ctx, user, day, week, month)
		if err == nil {
			s.mu.Lock()
			s.spent[user] = platformSpent{at: s.now(), day: day, amounts: amounts}
			s.mu.Unlock()
		}
		return amounts, err
	})
	if err != nil {
		slog.Error("platform_quota_spent_failed", "user_id", user, "error", err)
		return known.amounts
	}
	amounts, _ := value.(map[string]PlatformSpend)
	return amounts
}

// User returns one user's limits and spending, read now, for every platform.
func (s *PlatformQuotaService) User(ctx context.Context, user int64) ([]PlatformQuotaView, error) {
	limits, err := s.store.Limits(ctx)
	if err != nil {
		return nil, err
	}
	day, week, month := s.windows()
	spent, err := s.store.Spent(ctx, user, day, week, month)
	if err != nil {
		return nil, err
	}
	out := []PlatformQuotaView{}
	for _, platform := range capability.ProviderPlatforms() {
		out = append(out, PlatformQuotaView{Platform: platform, PlatformQuota: limits[user][platform], PlatformSpend: spent[platform]})
	}
	return out, nil
}

// SetUser replaces all limits of one user; platforms without a limit are dropped.
func (s *PlatformQuotaService) SetUser(ctx context.Context, user int64, limits map[string]PlatformQuota) error {
	known := map[string]bool{}
	for _, platform := range capability.ProviderPlatforms() {
		known[platform] = true
	}
	kept := map[string]PlatformQuota{}
	for platform, q := range limits {
		if !known[platform] {
			return ErrPlatformQuotaInvalid
		}
		for _, limit := range []*float64{q.Daily, q.Weekly, q.Monthly} {
			if limit != nil && (math.IsNaN(*limit) || *limit < 0 || *limit > platformQuotaMaxUSD) {
				return ErrPlatformQuotaInvalid
			}
		}
		if !q.empty() {
			kept[platform] = q
		}
	}
	if err := s.store.Replace(ctx, user, kept); err != nil {
		return err
	}
	s.mu.Lock()
	s.limitsAt = time.Time{}
	s.mu.Unlock()
	return nil
}
