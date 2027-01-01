package messages

import (
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
)

// thread_error.go recognizes the upstream 404 that clients act on, which is then
// answered with the fixed anthropic.ThreadNotFoundBody so nothing private is
// relayed.

// threadNotFound reports whether the upstream no longer holds the thread that
// previous_message_id refers to, which is usual after another provider served
// the previous turn. Upstreams without error details are recognized by message.
func threadNotFound(status int, body []byte) bool {
	if status != http.StatusNotFound || !gjson.ValidBytes(body) {
		return false
	}
	failure := gjson.GetBytes(body, "error")
	if failure.Get("type").String() != "not_found_error" {
		return false
	}
	if code := failure.Get("details.error_code").String(); code != "" {
		return code == "thread_not_found"
	}
	message := strings.ToLower(failure.Get("message").String())
	return strings.Contains(message, "thread state") && strings.Contains(message, "previous_message_id")
}
