package provider

import (
	"time"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_quota.go is a Pikeway addition. It exposes the vendor quota windows the
// scheduler already samples, and the Extra keys Pikeway stores on a provider.

const (
	// PikewayUserOffExtraKey is true while a customer keeps the provider off. SQL
	// in provider/postgres and routing/postgres reads the same key.
	PikewayUserOffExtraKey          = "pikeway_user_off"
	PikewayUserOffByExtraKey        = "pikeway_user_off_by"       // last switching user; 0 = admin
	PikewayUserOffAtExtraKey        = "pikeway_user_off_at"       // RFC3339
	PikewayAntigravityQuotaExtraKey = "pikeway_antigravity_quota" // last quota Google reported
	PikewayClaudePlanExtraKey       = "claude_plan"               // display name: Pro, Max, Ultra
	PikewayClaudePlanTierExtraKey   = "claude_plan_tier"          // raw rate_limit_tier
	PikewayClaudePlanAtExtraKey     = "claude_plan_checked_at"    // RFC3339
)

// pikewayExtraFieldPolicies keeps our keys out of reach of the provider form.
// Only the customer switch matters to the scheduler.
func pikewayExtraFieldPolicies() []extraFieldPolicyEntry {
	stored := ExtraFieldPolicy{ManagedConfiguration: true, DiscardOnDuplicate: true, SchedulerSync: SchedulerSyncNone}
	settings := ExtraFieldPolicy{DiscardOnDuplicate: true, SchedulerSync: SchedulerSyncNone} // spends credits, so a copy starts without it
	return []extraFieldPolicyEntry{
		{key: PikewayUserOffExtraKey, policy: ExtraFieldPolicy{ManagedConfiguration: true, DiscardOnDuplicate: true, IncludeInSchedulerMeta: true, SchedulerSync: SchedulerSyncBucket}},
		{key: PikewayUserOffByExtraKey, policy: stored},
		{key: PikewayUserOffAtExtraKey, policy: stored},
		{key: PikewayAntigravityQuotaExtraKey, policy: stored},
		{key: PikewayClaudePlanExtraKey, policy: stored},
		{key: PikewayClaudePlanTierExtraKey, policy: stored},
		{key: PikewayClaudePlanAtExtraKey, policy: stored},
		{key: PikewayCodexResetStateKey, policy: stored},
		{key: PikewayCodexResetEnabledKey, policy: settings},
		{key: PikewayCodexReset5hThresholdKey, policy: settings},
		{key: PikewayCodexReset7dThresholdKey, policy: settings},
		{key: PikewayCodexReset5hDisabledKey, policy: settings},
		{key: PikewayCodexReset7dDisabledKey, policy: settings},
	}
}

// PikewayUserOff reports whether a customer switched the provider off. It is
// separate from Schedulable, which administrators and error handling own.
func (r *Record) PikewayUserOff() bool {
	if r == nil {
		return false
	}
	off, _ := r.Extra[PikewayUserOffExtraKey].(bool)
	return off
}

// PikewayQuotaWindows returns every sampled vendor window, including unused and
// ended ones, which the scheduler's own selection drops.
func PikewayQuotaWindows(r *Record, now time.Time) []*SchedulingThresholdCandidate {
	if r == nil {
		return nil
	}
	switch r.Platform {
	case capability.PlatformOpenAI:
		return openAIThresholdCandidates(r, now)
	case capability.PlatformAnthropic:
		return pikewayAnthropicWindows(r)
	case capability.PlatformGrok:
		if _, ok := r.Extra["grok_sched_utilization"]; !ok {
			return nil
		}
		return grokThresholdCandidates(r)
	case capability.PlatformKimi, capability.PlatformZhipu, capability.PlatformMinimax, capability.PlatformCommandCode:
		return CodingPlanThresholdCandidates(r, r.Platform)
	case capability.PlatformOllamaCloud:
		return OllamaCloudThresholdCandidates(r)
	}
	return nil
}

// pikewayAnthropicWindows keeps a window at 0%: it can never pause a provider,
// but users still want to see it.
func pikewayAnthropicWindows(r *Record) []*SchedulingThresholdCandidate {
	var out []*SchedulingThresholdCandidate
	if raw, ok := r.Extra["session_window_utilization"]; ok || r.SessionWindowEnd != nil {
		out = append(out, &SchedulingThresholdCandidate{
			Window: "5h", UsedPercent: parseSchedulingRatioAsPercent(raw), Until: CloneThresholdTime(r.SessionWindowEnd),
		})
	}
	for _, w := range []struct{ name, key string }{{"7d", "passive_usage_7d"}, {"7d_oi", "passive_usage_7d_oi"}} {
		raw, hasUsed := r.Extra[w.key+"_utilization"]
		reset, hasReset := r.Extra[w.key+"_reset"]
		if !hasUsed && !hasReset {
			continue
		}
		out = append(out, &SchedulingThresholdCandidate{
			Window: w.name, UsedPercent: parseSchedulingRatioAsPercent(raw), Until: parseSchedulingResetAt(reset),
		})
	}
	return out
}
