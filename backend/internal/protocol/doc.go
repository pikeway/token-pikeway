// Package protocol holds the wire facts that every client and upstream
// protocol shares: protocol names, reasoning efforts, usage, response events,
// and the reading of images and multipart headers. It only computes on values
// it is given; network access, storage, and provider policy stay with callers.
//
// Start with id.go for protocol names. Formats of one protocol live in the
// packages below this directory, and conversion between them in convert.
//
// File groups:
//   - id.go, response_event.go, response_model.go, and failure_status.go name
//     protocols and read response facts.
//   - reasoning.go, reasoning_replay.go, and server_search.go normalize request
//     controls.
//   - usage.go and usage_evidence.go describe token usage.
//   - context_limit.go recognizes prompts that do not fit the context window.
//   - image_*.go and multipart.go inspect media and form headers.
//   - claude_code_client.go recognizes Claude Code requests.
//   - google_request.go identifies requests that Google itself bills.
package protocol
