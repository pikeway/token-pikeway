package requeststate

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// pikeway_quota.go is a Pikeway addition: a user's spending limits per provider
// platform. A group can mix platforms, so the limit is applied when a provider
// is selected: a used-up platform is skipped and the others still serve.

// Refusal is what the client is told when one of our rules left no provider.
type Refusal struct {
	Message string
	Quota   bool // the user's own limit, not missing capacity
}

type quotaGuardKey struct{}

// PlatformQuotaReader returns the user's blocked platforms and the used-up window.
type PlatformQuotaReader func(ctx context.Context) map[string]string

type quotaGuard struct {
	read PlatformQuotaReader

	mu       sync.Mutex
	loaded   bool
	blocked  map[string]string
	platform string // first refused platform
	reported bool
}

type quotaError struct {
	refusal Refusal
	cause   error
}

func (e quotaError) Error() string { return e.refusal.Message }
func (e quotaError) Unwrap() error { return e.cause }

// WithPlatformQuota starts the limits for one request.
func WithPlatformQuota(ctx context.Context, read PlatformQuotaReader) context.Context {
	return context.WithValue(ctx, quotaGuardKey{}, &quotaGuard{read: read})
}

func quotaGuardFrom(ctx context.Context) *quotaGuard {
	if ctx == nil {
		return nil
	}
	guard, _ := ctx.Value(quotaGuardKey{}).(*quotaGuard)
	return guard
}

// RestartPlatformQuota reads the limits anew for the next turn of a long session.
func RestartPlatformQuota(ctx context.Context) {
	if guard := quotaGuardFrom(ctx); guard != nil {
		guard.mu.Lock()
		guard.loaded, guard.blocked, guard.platform, guard.reported = false, nil, "", false
		guard.mu.Unlock()
	}
}

// PlatformQuotaAllows decides during selection. The answer for a platform does
// not change within a request, so retries end.
func PlatformQuotaAllows(ctx context.Context, platform string) bool {
	guard := quotaGuardFrom(ctx)
	if guard == nil {
		return true
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if !guard.loaded {
		guard.loaded, guard.blocked = true, guard.read(ctx)
	}
	if guard.blocked[platform] == "" {
		return true
	}
	if guard.platform == "" {
		guard.platform = platform
	}
	return false
}

func (g *quotaGuard) refusal() Refusal {
	return Refusal{
		Quota:   true,
		Message: fmt.Sprintf("Your %s spending limit for %s is used up", g.blocked[g.platform], g.platform),
	}
}

// platformQuotaError returns nil unless the limits refused a provider.
func platformQuotaError(ctx context.Context, err error) error {
	guard := quotaGuardFrom(ctx)
	if guard == nil {
		return nil
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if guard.platform == "" {
		return nil
	}
	guard.reported = true
	return quotaError{refusal: guard.refusal(), cause: err}
}

// RefusalFrom recognizes the errors of ProfitSelectionError.
func RefusalFrom(err error) (Refusal, bool) {
	if IsProfitLimit(err) {
		return profitRefusal, true
	}
	if quota, ok := errors.AsType[quotaError](err); ok {
		return quota.refusal, true
	}
	return Refusal{}, false
}

// RequestRefusal tells whether a selection of this request failed because of our rules.
func RequestRefusal(ctx context.Context) (Refusal, bool) {
	if guard := quotaGuardFrom(ctx); guard != nil {
		guard.mu.Lock()
		defer guard.mu.Unlock()
		if guard.reported {
			return guard.refusal(), true
		}
	}
	if ProfitExhausted(ctx) {
		return profitRefusal, true
	}
	return Refusal{}, false
}
