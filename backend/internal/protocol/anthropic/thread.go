package anthropic

// thread.go holds the one Messages 404 that clients act on. A client that
// continues a server-side thread resends the full conversation when it reads
// thread_not_found; a generic 404 ends the conversation instead.

// ThreadNotFoundBody answers a thread continuation whose state is unavailable,
// whether the upstream lost it or the caller may not use it. Both cases share
// one body, so it never tells whether another user's thread exists.
const ThreadNotFoundBody = `{"type":"error","error":{"type":"not_found_error",` +
	`"message":"No thread state was found for the requested previous_message_id. Replay the full conversation with thread create to start a new thread.",` +
	`"details":{"error_code":"thread_not_found"}}}`
