package provider

import (
	"context"
	"strings"
	"time"
)

// health_usage.go applies concurrency, balance, and Coding Plan cooldowns
// to runtime scheduling and stored provider state. Kimi, Zhipu, and DeepSeek
// rejection handling keeps concurrency, balance, and Coding Plan pauses
// distinct. A concurrency response uses the short 429 cooldown without
// updating the forbidden-response counter. A balance response carries the
// current query fingerprint in its stored reason so the monitor can recognize
// the identity responsible for the pause.
//
// Runtime block notification precedes both temporary-pause and rate-limit
// persistence. Failed writes therefore leave any immediate scheduling block
// installed. Coding Plan rate limits use the earliest future reset in a
// matching limits snapshot, even when another window resets later; the caller
// receives a handled result once that deadline is selected.

// KimiConcurrencyLimitReason labels the short pause after a Kimi concurrency
// rejection, which ends as soon as another request finishes.
const KimiConcurrencyLimitReason = "cn_concurrency_limit"

// quotaExhaustedReason labels pauses after a Coding Plan reports its quota as
// used up with a forbidden response.
const quotaExhaustedReason = "cn_quota_exhausted"

// rateLimitQuotaGuardRatio is the used share of a quota window from which a
// 429 is treated as quota exhaustion, whatever its message says.
const rateLimitQuotaGuardRatio = 0.9

// ApplyInsufficientBalance notifies scheduling and attempts an identity-
// labelled pause for an insufficient-balance response. Callers provide the
// observed provider; an unavailable usage-query fingerprint
// is represented by "unknown", and trimmed upstream text is appended to the
// stored reason.
//
// The deadline spans two configured monitor intervals, using
// BalanceCooldownDuration for defaults. Notification precedes persistence, so a
// failed store write leaves any runtime block in effect. Later balance
// monitoring clears a pause only when its reason exactly matches the monitor
// reason for that fingerprint. An appended upstream explanation leaves this
// request-side reason different, so that recovery branch does not clear it.
func (s *HealthService) ApplyInsufficientBalance(
	ctx context.Context,
	provider *Record,
	upstreamMsg string,
) {
	identityHash := UsageMonitorIdentityFingerprint(provider)
	if identityHash == "" {
		// Fingerprint validation can fail for unsupported query
		// identities;
		// retain a recognizable balance reason for this request-side
		// pause.
		identityHash = "unknown"
	}
	msg := UsageMonitorReason(identityHash)
	if upstreamMsg = strings.TrimSpace(upstreamMsg); upstreamMsg != "" {
		msg += ": " + upstreamMsg
	}

	until := s.options.Now().Add(BalanceCooldownDuration(s.options.UsageMonitorIntervalMinutes))
	// Publish the immediate block before storing its fingerprint reason; a
	// failed write cannot retract the callback result.
	s.notifyProviderSchedulingBlocked(provider, until, "cn_insufficient_balance")
	if err := s.providerRepo.SetTempUnschedulable(ctx, provider.ID, until, msg); err != nil {
		s.options.Warn("cn_balance_set_temp_unschedulable_failed", "provider_id", provider.ID, "error", err)
		return
	}
	s.options.Info("cn_provider_insufficient_balance",
		"provider_id", provider.ID,
		"platform", provider.Platform,
		"until", until.UTC(),
	)
}

// BalanceCooldownDuration returns twice a positive monitoring interval in
// minutes, defaulting to twenty minutes. A computed duration below one minute
// is replaced by ten minutes before the caller stores a balance pause.
func BalanceCooldownDuration(intervalMinutes int) time.Duration {
	minutes := 10
	if intervalMinutes > 0 {
		minutes = intervalMinutes
	}
	// Cover two polling intervals before the pause expires.
	cooldown := time.Duration(minutes) * time.Minute * 2
	if cooldown < time.Minute {
		// Replace an undersized computed pause with ten minutes.
		cooldown = 10 * time.Minute
	}
	return cooldown
}

// CodingPlanQuotaSnapshotReset returns a copied earliest future reset from an
// identity-valid Coding Plan limits snapshot. Nil, other platforms,
// pay-as-you-go records, and snapshots with another mode return nil.
//
// All windows contribute reset times regardless of their recorded utilization.
// Expired or missing resets are skipped, so a short-window reset can end the
// pause before a later weekly reset. Callers can reevaluate remaining quota
// after that earlier deadline; nil means this snapshot supplies no future
// deadline.
func CodingPlanQuotaSnapshotReset(provider *Record, now time.Time) *time.Time {
	if provider == nil || !provider.SupportsUsageMonitoring() || !provider.IsCodingPlan() {
		return nil
	}
	snapshot := ValidUsageMonitorSnapshot(provider)
	if snapshot == nil || snapshot.Mode != "limits" {
		return nil
	}
	var earliest *time.Time
	// Include every observed window because a 429 response does not
	// identify
	// which window exhausted its allocation here.
	for _, limit := range snapshot.Limits {
		t := clonePointer(limit.ResetAt)
		if t == nil || !t.After(now) {
			continue
		}
		if earliest == nil || t.Before(*earliest) {
			earliest = t
		}
	}
	return earliest
}

// CodingPlanHasQuota reports whether an identity-valid snapshot shows spare
// quota in every window. Missing or incomplete snapshots return false, because
// they cannot rule out an exhausted window.
func CodingPlanHasQuota(provider *Record) bool {
	snapshot := ValidUsageMonitorSnapshot(provider)
	if snapshot == nil || snapshot.Mode != "limits" || len(snapshot.Limits) == 0 {
		return false
	}
	for _, limit := range snapshot.Limits {
		if limit.Limit == nil || *limit.Limit <= 0 {
			return false
		}
		var used float64
		switch {
		case limit.Used != nil:
			used = *limit.Used
		case limit.Remaining != nil:
			used = *limit.Limit - *limit.Remaining
		default:
			return false
		}
		if used/(*limit.Limit) >= rateLimitQuotaGuardRatio {
			return false
		}
	}
	return true
}

// ApplyCodingPlanQuotaCooldown applies a Coding Plan snapshot deadline and
// reports whether it was stored. Nil or providers from other platforms,
// pay-as-you-go records, snapshots without a future reset, and failed writes
// return false for the caller's other cooldown handling.
func (s *HealthService) ApplyCodingPlanQuotaCooldown(ctx context.Context, provider *Record) bool {
	until := CodingPlanQuotaSnapshotReset(provider, s.options.Now())
	return until != nil && s.ApplyObservedRateLimit(ctx, provider, *until)
}

// applyCodingPlanForbiddenQuota pauses a Coding Plan whose quota window is used
// up. Kimi reports this state as 403; it ends with the window, so it must not
// count toward disabling the provider. Without a usable snapshot the pause
// uses the ordinary 403 cooldown length.
func (s *HealthService) applyCodingPlanForbiddenQuota(ctx context.Context, provider *Record, message string) {
	if s.ApplyCodingPlanQuotaCooldown(ctx, provider) {
		return
	}
	reason := quotaExhaustedReason
	if message = strings.TrimSpace(message); message != "" {
		reason += ": " + message
	}
	until := s.options.Now().Add(OpenAI403CooldownMinutesDefault * time.Minute)
	s.notifyProviderSchedulingBlocked(provider, until, quotaExhaustedReason)
	if err := s.providerRepo.SetTempUnschedulable(ctx, provider.ID, until, reason); err != nil {
		s.options.Warn("cn_quota_exhausted_set_temp_unschedulable_failed", "provider_id", provider.ID, "error", err)
	}
}
