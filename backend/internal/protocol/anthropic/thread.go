package anthropic

import (
	"strings"

	"github.com/tidwall/gjson"
)

// thread.go holds the one Messages 404 that clients act on. A client that
// continues a server-side thread resends the full conversation when it reads
// thread_not_found; a generic 404 ends the conversation instead.

// ThreadNotFoundBody answers a thread continuation whose state is unavailable,
// whether the upstream lost it or the caller may not use it. Both cases share
// one body, so it never tells whether another user's thread exists.
const ThreadNotFoundBody = `{"type":"error","error":{"type":"not_found_error",` +
	`"message":"No thread state was found for the requested previous_message_id. Replay the full conversation with thread create to start a new thread.",` +
	`"details":{"error_code":"thread_not_found"}}}`

// threadReferencePaths are the fields that name the stored message a request
// continues from.
var threadReferencePaths = []string{"thread.previous_message_id", "previous_message_id"}

// ThreadReferences returns the values in a request that name a stored message.
// Values other than strings are included, so that no caller mistakes a malformed
// reference for an absent one.
func ThreadReferences(request gjson.Result) []gjson.Result {
	var found []gjson.Result
	for _, path := range threadReferencePaths {
		value := request.Get(path)
		if value.Exists() && value.Type != gjson.Null && (value.Type != gjson.String || strings.TrimSpace(value.Str) != "") {
			found = append(found, value)
		}
	}
	return found
}
