package anthropic

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
)

// pikeway_cloak_headers.go normalizes Claude Code wire header casing, header order lists, and first-party beta token slots.
// Wire casing is applied only for first-party Anthropic targets, matching native Claude Code 2.1.321; custom gateways
// keep caller or builder casing. Ordered writing is a hook for transports that support explicit header ordering.

var (
	// claudeCloakWireHeaderCasing maps lowercase names to Claude Code wire spellings on first-party Anthropic targets.
	claudeCloakWireHeaderCasing = map[string]string{
		"anthropic-beta":                            "anthropic-beta",
		"anthropic-version":                         "anthropic-version",
		"anthropic-dangerous-direct-browser-access": "anthropic-dangerous-direct-browser-access",
		"x-app":                       "x-app",
		"x-claude-code-prompt-id":     "x-claude-code-prompt-id",
		"x-claude-code-request-class": "x-claude-code-request-class",
		"x-claude-code-sandy-plover":  "x-claude-code-sandy-plover",
		"x-claude-code-session-id":    "X-Claude-Code-Session-Id",
		"x-client-request-id":         "x-client-request-id",
		"x-stainless-os":              "X-Stainless-OS",
	}

	// claudeCloakMessagesHeaderOrder places the three lowercase x-claude-code-* headers after x-app.
	claudeCloakMessagesHeaderOrder = []string{
		"Accept",
		"Authorization",
		"Content-Type",
		"User-Agent",
		"X-Claude-Code-Session-Id",
		"X-Stainless-Arch",
		"X-Stainless-Lang",
		"X-Stainless-OS",
		"X-Stainless-Package-Version",
		"X-Stainless-Retry-Count",
		"X-Stainless-Runtime",
		"X-Stainless-Runtime-Version",
		"X-Stainless-Timeout",
		"anthropic-beta",
		"anthropic-dangerous-direct-browser-access",
		"anthropic-version",
		"x-app",
		"x-claude-code-prompt-id",
		"x-claude-code-request-class",
		"x-claude-code-sandy-plover",
		"x-client-request-id",
		"Connection",
		"Host",
		"Accept-Encoding",
		"Content-Length",
	}

	// claudeCloakFirstPartyBetaOrder follows Claude Code 2.1.321 with tool-provenance ahead of thinking-token-count.
	claudeCloakFirstPartyBetaOrder = []string{
		"claude-code-20250219",
		"oauth-2025-04-20",
		"context-1m-2025-08-07",
		"interleaved-thinking-2025-05-14",
		"redact-thinking-2026-02-12",
		"context-management-2025-06-27",
		"prompt-caching-scope-2026-01-05",
		"mid-conversation-system-2026-04-07",
		"per-turn-control-2026-07-01",
		"timing-2026-09-09",
		"mid-conversation-tool-changes-2026-07-01",
		"inline-tools-2026-09-15",
		"advisor-tool-2026-03-01",
		"tool-provenance-2026-10-26",
		"thinking-token-count-2026-05-13",
		"advanced-tool-use-2025-11-20",
		"mid-conversation-system-clear-at-2026-08-21",
		"effort-2025-11-24",
		"dangerous-tool-use-2026-09-03",
		"server-side-fallback-2026-06-01",
		"fallback-credit-2026-06-01",
		"structured-outputs-2025-12-15",
		"thinking-binding-controls-2026-08-01",
		"thinking-display-updates-2026-08-18",
		"thinking-resumption-2026-07-17",
		"fast-mode-2026-02-01",
		"afk-mode-2026-01-31",
		"extended-cache-ttl-2025-04-11",
		"prompt-caching-evict-2026-05-12",
		"cache-diagnosis-2026-04-07",
		"message-threads-2026-08-12",
	}
)

// ClaudeCloakIDMessagesHeaderOrder returns a fresh copy of the Claude Code Messages header order with the three
// x-claude-code-prompt-id / request-class / sandy-plover names immediately after x-app and before x-client-request-id.
func ClaudeCloakIDMessagesHeaderOrder() []string {
	return slices.Clone(claudeCloakMessagesHeaderOrder)
}

// NormalizeClaudeCloakHeaderCasing returns a deep copy of h with Claude Code wire casing applied on first-party targets.
// Third-party targets (or non-Anthropic URLs) receive an unmodified copy of the input keys. Multiple case spellings of a
// recognized header are consolidated into one wire key with values concatenated in sorted original-key order.
// Because lowercase keys are invisible to canonical Header.Get lookups, assign the result right before transport dispatch.
func NormalizeClaudeCloakHeaderCasing(h http.Header, targetURL string) http.Header {
	if h == nil {
		return nil
	}
	if !claudeCloakIsFirstPartyURL(targetURL) {
		return h.Clone()
	}
	keys := make([]string, 0, len(h))
	for key := range h {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	out := make(http.Header, len(h))
	for _, key := range keys {
		wireKey := key
		if mapped, ok := claudeCloakWireHeaderCasing[strings.ToLower(key)]; ok {
			wireKey = mapped
		}
		out[wireKey] = append(out[wireKey], slices.Clone(h[key])...)
	}
	return out
}

// WriteClaudeCloakOrderedHeaders invokes write once per present header in ClaudeCloakIDMessagesHeaderOrder order,
// followed by unrecognized headers sorted by lowercase name, using wire casing for first-party targets.
// It never mutates h. Plain Go http.Header maps handed to stdlib net/http do not guarantee wire order, and HTTP/2
// HPACK lowercases field names on the wire; callers needing ordered serialization must pass this hook to a custom
// ordered HTTP/2 or HTTP/1 writer or map the sequence onto their transport's header-order option.
func WriteClaudeCloakOrderedHeaders(h http.Header, targetURL string, write func(name string, values []string)) {
	if h == nil || write == nil {
		return
	}
	normalized := NormalizeClaudeCloakHeaderCasing(h, targetURL)
	keys := make([]string, 0, len(normalized))
	for key := range normalized {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	byLower := make(map[string]string, len(normalized))
	for _, key := range keys {
		lower := strings.ToLower(key)
		if _, exists := byLower[lower]; !exists {
			byLower[lower] = key
		}
	}
	emitted := make(map[string]bool, len(normalized))
	for _, orderedName := range claudeCloakMessagesHeaderOrder {
		lower := strings.ToLower(orderedName)
		if emitted[lower] {
			continue
		}
		actual, ok := byLower[lower]
		if !ok || len(normalized[actual]) == 0 {
			continue
		}
		emitted[lower] = true
		write(actual, slices.Clone(normalized[actual]))
	}
	var remaining []string
	for lower := range byLower {
		if !emitted[lower] {
			remaining = append(remaining, lower)
		}
	}
	slices.Sort(remaining)
	for _, lower := range remaining {
		actual := byLower[lower]
		if len(normalized[actual]) > 0 {
			write(actual, slices.Clone(normalized[actual]))
		}
	}
}

// NormalizeClaudeCloakBetaOrder returns a canonical comma-separated anthropic-beta value for Claude Code 2.1.321.
// Known first-party betas follow claudeFirstPartyBetaCanonicalOrder with tool-provenance-2026-10-26 immediately ahead
// of thinking-token-count-2026-05-13. Unknown beta tokens keep their first-seen relative order after known tokens.
// Empty tokens are dropped and duplicate tokens deduplicated; empty or blank input returns an empty string.
func NormalizeClaudeCloakBetaOrder(beta string) string {
	seen := make(map[string]bool)
	var known, unknown []string
	for token := range strings.SplitSeq(beta, ",") {
		token = strings.TrimSpace(token)
		if token == "" || seen[token] {
			continue
		}
		seen[token] = true
		if slices.Contains(claudeCloakFirstPartyBetaOrder, token) {
			known = append(known, token)
		} else {
			unknown = append(unknown, token)
		}
	}
	if len(known) > 1 {
		rank := make(map[string]int, len(claudeCloakFirstPartyBetaOrder))
		for idx, token := range claudeCloakFirstPartyBetaOrder {
			rank[token] = idx
		}
		slices.SortStableFunc(known, func(a, b string) int {
			return cmp.Compare(rank[a], rank[b])
		})
	}
	return strings.Join(slices.Concat(known, unknown), ",")
}
