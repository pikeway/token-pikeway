package antigravity

import (
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// not_found.go recognizes the generic NOT_FOUND that Antigravity now and then
// returns for a healthy model. The next identical request usually succeeds.

const (
	// TransientNotFoundRetryDelay separates attempts after a generic NOT_FOUND.
	TransientNotFoundRetryDelay = 200 * time.Millisecond
	// TransientNotFoundRetries limits those attempts, since an account without
	// access to the model can receive the same answer every time.
	TransientNotFoundRetries = 3

	googleRPCCodeNotFound = 5 // gRPC NOT_FOUND, used by errors inside a 200 stream
)

// IsTransientNotFound reports whether a failure is the generic Google answer
// "Requested entity was not found" without a stated cause. A reason in the error
// details, another message, or another code names a real cause and never matches.
func IsTransientNotFound(status int, body []byte) bool {
	failure := gjson.GetBytes(body, "error")
	if !failure.Exists() {
		failure = gjson.GetBytes(body, "0.error") // non-SSE stream replies are arrays
	}
	if !failure.IsObject() {
		failure = gjson.GetBytes(body, "response.error")
	}
	message := strings.TrimSuffix(strings.TrimSpace(failure.Get("message").String()), ".")
	if !strings.EqualFold(message, "Requested entity was not found") || failure.Get("type").Exists() {
		return false
	}
	if state := failure.Get("status").String(); state != "" && state != "NOT_FOUND" {
		return false
	}
	code := failure.Get("code").Int()
	if code != 0 && code != googleRPCCodeNotFound && code != http.StatusNotFound {
		return false
	}
	for _, detail := range failure.Get("details").Array() {
		if detail.Get("reason").String() != "" {
			return false
		}
	}
	for _, entry := range failure.Get("errors").Array() {
		if reason := entry.Get("reason").String(); reason != "" && reason != "notFound" {
			return false
		}
	}
	return status == http.StatusNotFound || code == googleRPCCodeNotFound || code == http.StatusNotFound
}
