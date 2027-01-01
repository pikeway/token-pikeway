package anthropic

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// rate_limit_observation.go selects Anthropic quota cooldown endpoints from
// reset times and exhaustion observations.
// Anthropic quota signals can describe a five-hour window, a seven-day window,
// or a Fable-specific weekly window. Selection keeps the five-hour reset
// separately when a weekly limit controls cooldown, so session accounting can
// retain its shorter endpoint.
//
// Every reset is validated against the longest window it can describe and
// accepts seconds or milliseconds. A 429 follows a window reset only when that
// window is exhausted or its state is unknown; a request-rate limit follows
// Retry-After, and an overage or Fable rejection yields no provider-wide
// endpoint. Fable selection can use the aggregate reset when its own reset is
// unusable. These parsers return observations; provider health code decides
// persistence, model scope, and recovery.

const (
	// FableWindowReason identifies exhausted model-specific weekly quota
	// observations passed to provider health for persistence and recovery
	// decisions.
	FableWindowReason = "anthropic_7d_oi_window_exhausted"

	// maxProviderCooldown bounds provider-wide resets. It accepts one day beyond
	// the weekly window, the longest one; a later time is a billing boundary.
	maxProviderCooldown = 8 * 24 * time.Hour
)

// RateLimitReset separates selected cooldown timing from five-hour session
// timing.
type RateLimitReset struct {
	ResetAt time.Time // selected cooldown endpoint
	// QuotaWindow reports that ResetAt ends a quota window. A request-rate limit
	// leaves it false, so callers keep the session window untouched.
	QuotaWindow bool
	// FiveHourReset retains a parsed session endpoint even when ResetAt follows a
	// weekly cooldown; nil means no five-hour reset was parsed.
	FiveHourReset *time.Time // optional session endpoint
}

// WindowLimit identifies an exhausted quota window and its usable reset.
type WindowLimit struct {
	Window  string    // selected quota label
	ResetAt time.Time // validated reset endpoint
	// FiveHourReset carries a valid short-window reset alongside provider
	// exhaustion; Fable-only results leave it nil because their window is
	// model-specific.
	FiveHourReset *time.Time // optional session endpoint
	Reason        string     // persisted exhaustion reason
}

// SelectExhaustedWindow returns a usable exhausted five-hour or seven-day
// observation at now. Rejected status, surpassed-threshold, or full utilization
// marks a window exhausted.
//
// A valid exhausted weekly window takes precedence and retains any valid
// five-hour reset separately. If its reset is unusable, a valid exhausted
// five-hour window can still win. Per-window resets need to lie within the
// future horizon before selection; no eligible window returns nil for the
// provider health caller.
func SelectExhaustedWindow(headers http.Header, now time.Time) *WindowLimit {
	reset5h, ok5hReset := parseWindowReset(headers, "5h", now)
	reset7d, ok7dReset := parseWindowReset(headers, "7d", now)

	exceeded5h := isWindowExhausted(headers, "5h")
	exceeded7d := isWindowExhausted(headers, "7d")

	// A usable exhausted weekly window takes precedence over a usable session
	// window, while carrying the shorter reset separately for session accounting
	// in the health caller.
	if exceeded7d && ok7dReset {
		limit := &WindowLimit{
			Window:  "7d",
			ResetAt: reset7d,
			Reason:  "anthropic_7d_window_exhausted",
		}
		if ok5hReset {
			limit.FiveHourReset = &reset5h
		}
		return limit
	}
	if exceeded5h && ok5hReset {
		return &WindowLimit{
			Window:        "5h",
			ResetAt:       reset5h,
			FiveHourReset: &reset5h,
			Reason:        "anthropic_5h_window_exhausted",
		}
	}
	return nil
}

// isWindowExhausted reports a rejected status or exceeded quota for window.
func isWindowExhausted(headers http.Header, window string) bool {
	return isWindowRejected(headers, window) || isWindowExceeded(headers, window)
}

// isWindowRejected reports a trimmed, case-insensitive rejected status for
// window.
func isWindowRejected(headers http.Header, window string) bool {
	return strings.EqualFold(strings.TrimSpace(headers.Get("anthropic-ratelimit-unified-"+window+"-status")), "rejected")
}

// parseWindowReset parses a window's reset using its future horizon. The
// five-hour window permits six hours ahead, while other windows permit eight
// days; invalid or out-of-range reset values return false.
func parseWindowReset(headers http.Header, window string, now time.Time) (time.Time, bool) {
	maxAge := maxProviderCooldown
	if window == "5h" {
		// Five-hour validation accepts one additional hour beyond that window.
		maxAge = 6 * time.Hour
	}
	return parseResetTimestamp(headers.Get("anthropic-ratelimit-unified-"+window+"-reset"), now, maxAge)
}

// parseResetTimestamp accepts trimmed integer timestamps within (now,
// now+maxAge]. Integers above the milliseconds threshold are reduced to
// seconds, and malformed, expired, or too-distant values return a zero time and
// false.
func parseResetTimestamp(raw string, now time.Time, maxAge time.Duration) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	ts, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	// Values classified as milliseconds would otherwise enter validation as
	// far-future seconds; reduce their precision before comparing the accepted
	// reset horizon.
	if ts > 1e11 {
		ts /= 1000
	}
	resetAt := time.Unix(ts, 0)
	if !resetAt.After(now) || resetAt.After(now.Add(maxAge)) {
		return time.Time{}, false
	}
	return resetAt, true
}

// SelectFableWindowLimit returns a Fable weekly limit when rejection status or
// utilization indicates exhaustion. Its own future reset is preferred; a
// missing or unusable value tries the aggregate reset under the same eight-day
// horizon.
//
// No exhaustion or no usable reset returns nil, letting the provider health
// caller leave that window unobserved. The result names 7d_oi and carries
// FableWindowReason but has no five-hour reset, because this model-specific
// window is separate from session accounting.
func SelectFableWindowLimit(headers http.Header, now time.Time) *WindowLimit {
	if !isWindowExhausted(headers, "7d_oi") {
		return nil
	}
	resetAt, ok := parseWindowReset(headers, "7d_oi", now)
	// An exhausted Fable signal can lack a usable dedicated reset. Try the
	// aggregate endpoint under the same future horizon before withholding the
	// observation.
	if !ok {
		resetAt, ok = parseAggregateReset(headers, now)
	}
	if !ok {
		return nil
	}
	return &WindowLimit{
		Window:  "7d_oi",
		ResetAt: resetAt,
		Reason:  FableWindowReason,
	}
}

// FableRecoveredUtilization returns the reported Fable weekly utilization as a
// fraction when the response does not mark that window as exhausted. A missing
// or malformed reading returns nil, so absence is never read as zero usage.
func FableRecoveredUtilization(headers http.Header) *float64 {
	if isWindowExhausted(headers, "7d_oi") {
		return nil
	}
	utilization, err := strconv.ParseFloat(headers.Get("anthropic-ratelimit-unified-7d_oi-utilization"), 64)
	if err != nil {
		return nil
	}
	return &utilization
}

// CreditsReset returns the aggregate reset of a missing-credits response. Such
// a restriction can last longer than a quota window, so up to one year is
// accepted; an unusable value returns nil.
func CreditsReset(headers http.Header, now time.Time) *time.Time {
	reset, ok := parseResetTimestamp(headers.Get("anthropic-ratelimit-unified-reset"), now, 366*24*time.Hour)
	if !ok {
		return nil
	}
	return &reset
}

// parseAggregateReset reads the aggregate reset with an eight-day future
// horizon. It delegates seconds or milliseconds conversion and rejects
// malformed, expired, and more distant values through parseResetTimestamp.
func parseAggregateReset(headers http.Header, now time.Time) (time.Time, bool) {
	return parseResetTimestamp(headers.Get("anthropic-ratelimit-unified-reset"), now, maxProviderCooldown)
}

// HasUnifiedReset reports whether headers carry any provider-wide Anthropic
// reset, including through a relay of another platform.
func HasUnifiedReset(headers http.Header) bool {
	for _, name := range []string{"reset", "5h-reset", "7d-reset"} {
		if headers.Get("anthropic-ratelimit-unified-"+name) != "" {
			return true
		}
	}
	return false
}

// SelectRateLimitReset returns the provider-wide cooldown endpoint of a 429
// observed at now, or nil when no usable signal exists and the caller applies
// its configured fallback.
//
// An exhausted window lasts until its reset, taken from the aggregate reset
// when its own is unusable. An overage or Fable rejection says nothing about
// the shared account and returns nil. Any other 429 is a request-rate limit:
// Retry-After decides, and window resets only serve as a conservative choice
// while the state of the windows is unknown.
func SelectRateLimitReset(headers http.Header, now time.Time) *RateLimitReset {
	if limit := SelectExhaustedWindow(headers, now); limit != nil {
		return &RateLimitReset{ResetAt: limit.ResetAt, QuotaWindow: true, FiveHourReset: limit.FiveHourReset}
	}
	if isOverageOnlyRejection(headers) {
		return nil
	}

	var fiveHourReset *time.Time
	if reset, ok := parseWindowReset(headers, "5h", now); ok {
		fiveHourReset = &reset
	}
	windowsHealthy := isWindowHealthy(headers, "5h") && isWindowHealthy(headers, "7d")
	exhausted := isWindowExhausted(headers, "5h") || isWindowExhausted(headers, "7d")
	rejected := isAggregateRejected(headers)
	aggregate, aggregateOK := parseAggregateReset(headers, now)
	aggregateOK = aggregateOK && !isOverageBillingReset(headers)

	if aggregateOK && (exhausted || rejected && !windowsHealthy) {
		return &RateLimitReset{ResetAt: aggregate, QuotaWindow: true, FiveHourReset: fiveHourReset}
	}
	if reset := upstream.RetryAfterResetTime(headers, now); reset != nil && !reset.After(now.Add(maxProviderCooldown)) {
		return &RateLimitReset{ResetAt: *reset}
	}
	if aggregateOK && (rejected || !windowsHealthy) {
		return &RateLimitReset{ResetAt: aggregate, QuotaWindow: true, FiveHourReset: fiveHourReset}
	}
	if windowsHealthy {
		return nil
	}
	// Resets without status or utilization cannot rule exhaustion out. Follow the
	// earlier endpoint, which is checked again soonest.
	chosen := fiveHourReset
	if reset, ok := parseWindowReset(headers, "7d", now); ok && (chosen == nil || reset.Before(*chosen)) {
		chosen = &reset
	}
	if chosen == nil {
		return nil
	}
	return &RateLimitReset{ResetAt: *chosen, QuotaWindow: true, FiveHourReset: fiveHourReset}
}

// isOverageOnlyRejection reports a 429 that rejects paid overage or the Fable
// window while neither shared window is exhausted. Upstream can omit the shared
// windows from an overage claim; any other incomplete evidence returns false,
// which keeps the provider-wide cooldown.
func isOverageOnlyRejection(headers http.Header) bool {
	if !isAggregateRejected(headers) || isWindowExhausted(headers, "5h") || isWindowExhausted(headers, "7d") {
		return false
	}
	overageClaim := hasOverageClaim(headers)
	if !overageClaim && !isWindowExhausted(headers, "7d_oi") && !isWindowRejected(headers, "overage") {
		return false
	}
	return (isWindowHealthy(headers, "5h") || overageClaim && !hasWindowState(headers, "5h")) &&
		(isWindowHealthy(headers, "7d") || overageClaim && !hasWindowState(headers, "7d"))
}

// isOverageBillingReset reports an aggregate reset that repeats the overage
// reset of an overage claim, which is the end of the billing period.
func isOverageBillingReset(headers http.Header) bool {
	reset := strings.TrimSpace(headers.Get("anthropic-ratelimit-unified-reset"))
	return hasOverageClaim(headers) && reset == strings.TrimSpace(headers.Get("anthropic-ratelimit-unified-overage-reset"))
}

// hasOverageClaim reports whether the limit that decided the response covers
// overage usage.
func hasOverageClaim(headers http.Header) bool {
	return strings.Contains(strings.ToLower(headers.Get("anthropic-ratelimit-unified-representative-claim")), "overage")
}

// isAggregateRejected reports a rejected aggregate status.
func isAggregateRejected(headers http.Header) bool {
	return strings.EqualFold(strings.TrimSpace(headers.Get("anthropic-ratelimit-unified-status")), "rejected")
}

// hasWindowState reports whether window carries a status or utilization.
func hasWindowState(headers http.Header, window string) bool {
	prefix := "anthropic-ratelimit-unified-" + window + "-"
	return headers.Get(prefix+"status") != "" || headers.Get(prefix+"utilization") != ""
}

// isWindowHealthy reports explicit evidence that window still has quota: an
// allowed status or a utilization from zero to below one, with no exhaustion
// signal. Missing or malformed evidence returns false.
func isWindowHealthy(headers http.Header, window string) bool {
	if isWindowExhausted(headers, window) {
		return false
	}
	prefix := "anthropic-ratelimit-unified-" + window + "-"
	switch strings.ToLower(strings.TrimSpace(headers.Get(prefix + "status"))) {
	case "allowed", "allowed_warning":
		return true
	}
	utilization, err := strconv.ParseFloat(headers.Get(prefix+"utilization"), 64)
	return err == nil && utilization >= 0 && utilization < 1
}

// isWindowExceeded reports surpassed-threshold=true or utilization at least one
// minus the rounding tolerance. Threshold text is case-insensitive but
// untrimmed, and missing or malformed utilization leaves that numeric test
// false.
func isWindowExceeded(headers http.Header, window string) bool {
	prefix := "anthropic-ratelimit-unified-" + window + "-"

	if st := headers.Get(prefix + "surpassed-threshold"); strings.EqualFold(st, "true") {
		return true
	}

	if utilStr := headers.Get(prefix + "utilization"); utilStr != "" {
		if util, err := strconv.ParseFloat(utilStr, 64); err == nil && util >= 1.0-1e-9 {
			// Numeric exhaustion still applies when surpassed-threshold is absent or false.
			return true
		}
	}

	return false
}
