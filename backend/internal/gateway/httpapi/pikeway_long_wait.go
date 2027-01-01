package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// pikeway_long_wait.go is a Pikeway addition: it makes clients end a turn whose
// capacity returns much later. Codex sleeps a whole Retry-After before it asks
// again, so a used-up weekly window left it waiting for hours without an error.
// The signals come from Magpie.
//
//   - Every protocol: X-Should-Retry: false, which the Anthropic and OpenAI SDKs
//     read before the status.
//   - Responses: a rate limit becomes the error type usage_limit_reached with
//     resets_at, which Codex reports instead of retrying. Codex words that as
//     the user's own limit, so our message goes along in the header it shows.
//
// Retry-After keeps its value: a gateway in front of this one cools down by it.

// Limits and context keys of long waits.
const (
	longWait         = 5 * time.Minute // longest wait that still counts as a passing rate limit
	longWaitUntilKey = "pikeway_long_wait_until"
)

// pikewayNoteWait tells the client not to retry when wait is long. Call it
// before the error body is written.
func pikewayNoteWait(c *gin.Context, wait time.Duration) {
	if c == nil || c.Writer == nil || c.Writer.Written() || wait <= longWait {
		return
	}
	c.Header("X-Should-Retry", "false")
	c.Set(longWaitUntilKey, time.Now().Add(wait))
}

// pikewayRetryAfterWait reads a Retry-After value of seconds or an HTTP date.
func pikewayRetryAfterWait(value string) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return time.Until(at)
	}
	return 0
}

// pikewayLongWaitError rewrites the error object of a rate limit for Responses
// clients when a long wait was noted. Other errors stay as they are.
func pikewayLongWaitError(c *gin.Context, status int, envelope gin.H) gin.H {
	value, noted := c.Get(longWaitUntilKey)
	until, ok := value.(time.Time)
	detail, hasDetail := envelope["error"].(gin.H)
	if !noted || !ok || !hasDetail || status != http.StatusTooManyRequests || !InboundIsResponses(c) {
		return envelope
	}
	detail["type"] = "usage_limit_reached"
	detail["resets_at"] = until.Unix()
	detail["resets_in_seconds"] = int64(time.Until(until).Seconds())
	if message, _ := detail["message"].(string); message != "" && plainASCII(message) {
		c.Header("X-Codex-Promo-Message", strings.TrimRight(message, " ."))
	}
	return envelope
}

// plainASCII reports whether s may be sent as a header value to every client.
func plainASCII(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
