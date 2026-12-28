package provider

import (
	"fmt"
	"time"

	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// openai_quota_headroom.go calculates scheduler headroom from recent Codex
// quota observations.
// Scheduler headroom uses recent Codex utilization while missing or reset
// observations contribute the neutral factor. The seven-day window supplies
// the score, and a live five-hour window with less than ten percent left halves
// it. Finite utilization is interpreted as a percentage and clamped to zero
// through one; scheduling eligibility is assessed separately.

// Headroom scoring uses neutral defaults, a low-secondary-quota discount, and
// snapshot expiry.
const (
	openAIQuotaHeadroomNeutralFactor      = 0.5
	openAIQuotaHeadroomSecondaryLowRemain = 0.10
	openAIQuotaHeadroomSnapshotStaleAfter = 8 * time.Hour
)

// OpenAIQuotaHeadroomFactor turns the remaining seven-day Codex quota into a
// scheduler factor and discounts it when the five-hour window is almost used
// up. Nil records, absent Extra, stale timestamps, and a missing or reset
// weekly window return the neutral factor. Callers keep the record stable
// during evaluation; parsed NaN passes through the numeric reader and clamp.
func OpenAIQuotaHeadroomFactor(provider *Record, now time.Time) float64 {
	if provider == nil || len(provider.Extra) == 0 || openAIQuotaHeadroomSnapshotStale(provider.Extra, now) {
		return openAIQuotaHeadroomNeutralFactor
	}
	short, weekly := codexHeadroomWindows(provider.Extra)
	if weekly == "" || OpenAIQuotaWindowReset(provider.Extra, weekly, now) {
		return openAIQuotaHeadroomNeutralFactor
	}
	used := func(window string) float64 {
		percent, _ := ResolveProviderExtraNumber(provider.Extra, "codex_"+window+"_used_percent")
		return clampQuotaFactor(percent / 100)
	}
	factor := 1 - used(weekly)
	// A nearly exhausted short window discounts the weekly capacity, so high
	// weekly headroom cannot hide this pressure.
	if short != "" && !OpenAIQuotaWindowReset(provider.Extra, short, now) && 1-used(short) < openAIQuotaHeadroomSecondaryLowRemain {
		factor *= openAIQuotaHeadroomNeutralFactor
	}
	return factor
}

// codexHeadroomWindows names the stored fields that hold the five-hour and the
// seven-day usage; an empty name means no usable measurement. Upstream can swap
// its primary and secondary windows, so the normalized fields win and older
// snapshots with only raw fields are classified by their window length.
func codexHeadroomWindows(extra map[string]any) (short, weekly string) {
	measured := func(window string) bool {
		_, ok := ResolveProviderExtraNumber(extra, "codex_"+window+"_used_percent")
		return ok
	}
	rawShort, rawWeekly := "secondary", "primary"
	minutes := func(window string) *int {
		if value := ParseExtraInt(extra["codex_"+window+"_window_minutes"]); value > 0 {
			return &value
		}
		return nil
	}
	snapshot := wire.OpenAICodexUsageSnapshot{PrimaryUsedPercent: new(float64), PrimaryWindowMinutes: minutes("primary"), SecondaryWindowMinutes: minutes("secondary")}
	if snapshot.Normalize().Used5hPercent != nil {
		rawShort, rawWeekly = "primary", "secondary"
	}
	for _, name := range []string{"5h", rawShort} {
		if short == "" && measured(name) {
			short = name
		}
	}
	for _, name := range []string{"7d", rawWeekly} {
		if weekly == "" && measured(name) {
			weekly = name
		}
	}
	return short, weekly
}

// SchedulingWindowEnd returns when the five-hour window of a provider ends, for
// scheduler scores that prefer quota about to reset. Codex reports that time
// in its usage snapshot; other providers use their session window.
func (r *Record) SchedulingWindowEnd(now time.Time) *time.Time {
	if r.Platform == capability.PlatformOpenAI {
		if end := resolveOpenAIQuotaResetAt(r.Extra, "5h", now); end != nil && now.Before(*end) {
			return end
		}
	}
	return r.SessionWindowEnd
}

// openAIQuotaHeadroomSnapshotStale rejects missing, invalid, or eight-hour-old
// observation timestamps. It uses the supplied now for age; future timestamps
// remain fresh because their computed age is negative.
func openAIQuotaHeadroomSnapshotStale(extra map[string]any, now time.Time) bool {
	updatedRaw, ok := extra["codex_usage_updated_at"]
	if !ok {
		return true
	}
	updatedAt, err := ParseUsageTime(fmt.Sprint(updatedRaw))
	// Invalid observation time cannot establish recent headroom. Treat it as
	// stale so the scheduler receives the neutral factor for this missing age
	// evidence.
	if err != nil {
		return true
	}
	return now.Sub(updatedAt) >= openAIQuotaHeadroomSnapshotStaleAfter
}

// clampQuotaFactor bounds finite utilization fractions to zero through one for
// headroom. Values outside that range select an endpoint, while NaN passes
// through because neither comparison matches.
func clampQuotaFactor(v float64) float64 {
	// Headroom subtracts this clamped utilization fraction from one.
	switch {
	case v < 0:
		return 0
	case v > 1:
		return 1
	default:
		return v
	}
}
