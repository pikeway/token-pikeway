package upstream

import (
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// wait.go reads the retry deadline a provider supplies in Retry-After or in the
// text of a Google error.

// maxQuotaResetDelay accepts one day beyond a weekly quota window.
const maxQuotaResetDelay = 8 * 24 * time.Hour

// waitText matches the wait that Google writes into an error message, for
// example "Please retry in 850.2ms" or "Resets in 1h19m6s".
var waitText = regexp.MustCompile(`(?i)\b(retry|resets?) in ((?:[0-9]+(?:\.[0-9]+)?(?:ms|us|µs|μs|ns|s|m|h))+)\b`)

// RetryAfterResetTime interprets Retry-After as positive finite seconds or a
// future HTTP date relative to now. Invalid, nonpositive, and duration-sized
// overflow values return nil; numeric fractions convert to nanoseconds with
// fractional nanoseconds truncated.
func RetryAfterResetTime(headers http.Header, now time.Time) *time.Time {
	raw := strings.TrimSpace(headers.Get("Retry-After"))
	if seconds, err := strconv.ParseFloat(raw, 64); err == nil {
		if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || seconds >= float64(math.MaxInt64)/float64(time.Second) {
			return nil
		}
		// Convert the finite seconds delay to nanoseconds after the
		// range check; fractional nanoseconds truncate when forming the
		// duration used by cooldown consumers.
		reset := now.Add(time.Duration(seconds * float64(time.Second)))
		return &reset
	}
	if reset, err := http.ParseTime(raw); err == nil && reset.After(now) {
		return &reset
	}
	return nil
}

// WaitsFromText returns the longest retry hint and the longest quota reset that
// a Google error states, each zero when absent. A quota reset is bounded to the
// longest quota window.
func WaitsFromText(text string) (retry, reset time.Duration) {
	for _, match := range waitText.FindAllStringSubmatch(text, -1) {
		delay, err := time.ParseDuration(strings.ToLower(match[2]))
		if err != nil {
			continue
		}
		if strings.EqualFold(match[1], "retry") {
			retry = max(retry, delay)
		} else {
			reset = max(reset, min(delay, maxQuotaResetDelay))
		}
	}
	return retry, reset
}
