// Package session derives gateway affinity and stores continuation and ownership
// evidence across request turns. Parsed metadata, selected content, source
// identity, and explicit session headers supply different routing seeds. Callers
// choose the applicable evidence and check provider eligibility or response
// ownership before continuing a request through a remembered target.
//
// Memory stores retain prompt-cache bindings, opaque state, and
// local connection preferences. Shared cache capabilities provide provider and
// HTTP-owner persistence, first-group isolation, and optional controller or
// blocking operations. Their storage lifetimes and failure behavior are distinct:
// provider-affinity misses permit routing recovery, while ownership failures remain
// part of the caller's authorization decision.
//
// Reading entry points:
//   - hash.go explains metadata, marked-content, source, and readable-text priority.
//   - extract.go lists every client signal that identifies a session, in order.
//   - openai_ws_state_store.go separates shared response identity from local
//     socket and ciphertext state.
//
// File groups:
//   - hash.go, openai_content_seed.go, client_id.go select content
//     or declared identity and validate persisted client IDs.
//   - info.go, extract.go, extract_body.go resolve one request into a SessionInfo
//     with its place in the session tree; identity.go selects the identifier each
//     purpose may use, family.go names the hints that link a session to its
//     parent, and log.go describes the result without raw identifiers.
//   - content_affinity.go digests canonical turns so a continued conversation
//     is recognized without a session ID; compaction_affinity.go identifies it
//     by its compaction item after the history was replaced.
//   - anthropic_prompt_cache.go, anthropic_rejected_signatures.go retain
//     continuation bindings and remember rejected Anthropic signatures.
//   - gemini_tool_calls.go retains original Gemini and Antigravity tool IDs
//     and replay tokens within the Key and upstream that produced them.
//   - openai_ws_state_store.go, compat_responses.go hold response continuity,
//     rejection sets, and opaque state.
//   - cyber_keys.go, cyber_transcript.go, cyber_blocks.go
//     derive explicit or transcript block identities and apply scoped storage
//     lookup.
//   - isolation.go, http_response_owner.go compare stored session groups or
//     response owners with the requesting identity.
//   - codex_turn_origins.go remembers the latest provider for an HTTP key/session pair.
//   - stores.go defines the cache capabilities consumed by gateway session handling.
package session
