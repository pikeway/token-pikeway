package gemini

import (
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// quota_observation.go derives Gemini rate-limit reset observations from daily
// quota messages and retry delay evidence.
// Google quota responses can carry a daily-limit message, a structured
// duration, or a human-readable retry hint. The caller supplies the
// calendar-specific daily reset, and this parser uses it when the message
// identifies a daily limit.
//
// If that reset is unavailable, the first parseable quotaResetDelay determines
// the observation before the textual retry hint is considered. Durations are
// rounded upward to whole seconds before adding the current Unix second, so
// fractional delay text is not shortened by integer truncation. The returned
// pointer is a scheduling observation; absent parseable evidence returns nil.

// retryInRegex recognizes the case-sensitive retry hint used after structured
// quota delays fail to provide a reset observation. Google writes short delays in
// smaller units, for example "Please retry in 850.2ms".
var retryInRegex = regexp.MustCompile(`Please retry in ((?:[0-9]+(?:\.[0-9]+)?(?:ms|us|µs|μs|ns|s|m|h))+)`)

const (
	// retryInfoType is the standard detail Vertex AI attaches to a 429.
	retryInfoType = "type.googleapis.com/google.rpc.RetryInfo"
	// maxRetryInfoDelay bounds a RetryInfo cooldown against absurd values.
	maxRetryInfoDelay = 15 * time.Minute
)

// ParseGeminiRateLimitResetTime returns the selected reset timestamp in Unix
// seconds, or nil when no source resolves it. A matching daily-quota message
// first uses a nonnil nextDaily result supplied by caller policy.
//
// Otherwise the first parseable structured quotaResetDelay wins, then a
// google.rpc.RetryInfo delay of at most fifteen minutes, then the textual hint. The duration is rounded upward and added to the current
// whole Unix second; negative structured durations are accepted as parsed.
// Parsing uses field extraction without whole-document validation, and the
// caller decides how this observation affects provider scheduling.
func ParseGeminiRateLimitResetTime(body []byte, nextDaily func() *int64) *int64 {
	// Let the caller calendar override transient delay hints for a daily-limit
	// message; a missing calendar observation continues through the ordinary
	// delay sources.
	errMsg := gjson.GetBytes(body, "error.message").String()
	if LooksLikeGeminiDailyQuota(errMsg) && nextDaily != nil {
		if ts := nextDaily(); ts != nil {
			return ts
		}
	}

	var found *int64
	gjson.GetBytes(body, "error.details").ForEach(func(_, detail gjson.Result) bool {
		v := detail.Get("metadata.quotaResetDelay").String()
		if v == "" {
			return true
		}
		if dur, err := time.ParseDuration(v); err == nil {
			// Round a fractional duration upward before converting to Unix seconds; a
			// 10.1-second delay contributes eleven seconds to this scheduling
			// observation.
			ts := time.Now().Unix() + int64(math.Ceil(dur.Seconds()))
			found = &ts
			return false
		}
		return true
	})
	if found != nil {
		return found
	}
	gjson.GetBytes(body, "error.details").ForEach(func(_, detail gjson.Result) bool {
		if detail.Get("@type").String() != retryInfoType {
			return true
		}
		if dur, err := time.ParseDuration(detail.Get("retryDelay").String()); err == nil && dur > 0 {
			ts := time.Now().Unix() + int64(math.Ceil(min(dur, maxRetryInfoDelay).Seconds()))
			found = &ts
		}
		return found == nil
	})
	if found != nil {
		return found
	}

	// When structured delay extraction fails, use the first textual retry hint so
	// compatible errors lacking metadata can still supply a scheduling timestamp.
	matches := retryInRegex.FindStringSubmatch(string(body))
	if len(matches) == 2 {
		if dur, err := time.ParseDuration(matches[1]); err == nil {
			ts := time.Now().Unix() + int64(math.Ceil(dur.Seconds()))
			return &ts
		}
	}

	return nil
}

// LooksLikeGeminiDailyQuota reports whether case-folded message text contains
// the daily-limit wording per day.
func LooksLikeGeminiDailyQuota(message string) bool {
	m := strings.ToLower(message)
	if strings.Contains(m, "per day") || strings.Contains(m, "requests per day") || strings.Contains(m, "quota") && strings.Contains(m, "per day") {
		return true
	}
	return false
}

// IsVertexSharedCapacity429 recognizes the 429 that Vertex AI sends when its
// shared pay-as-you-go pool has no capacity at that moment. It names no quota and
// carries no detail, so it says nothing about the project of the provider.
func IsVertexSharedCapacity429(body []byte) bool {
	value := gjson.GetBytes(body, "error")
	if !value.Exists() {
		value = gjson.GetBytes(body, "0.error")
	}
	if !value.IsObject() || !strings.EqualFold(strings.TrimSpace(value.Get("status").String()), "RESOURCE_EXHAUSTED") || len(value.Get("details").Array()) > 0 {
		return false
	}
	message := strings.ToLower(value.Get("message").String())
	return strings.Contains(message, "resource exhausted") && strings.Contains(message, "try again later") &&
		!strings.Contains(message, "quota") && !strings.Contains(message, "provisioned throughput")
}

// IsCachedContentNotFound recognizes the 403 for a cachedContent name that does
// not exist, expired, or belongs to another project. The client chose that name,
// so neither the provider's credentials nor another attempt can change the result.
func IsCachedContentNotFound(status int, body []byte) bool {
	return status == http.StatusForbidden && strings.Contains(strings.ToLower(string(body)), "cachedcontent not found")
}
