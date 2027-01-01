package anthropic

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_cloak_headers_test.go checks Claude Code wire casing, header order, and beta canonical slot placement.

const (
	pikewayClaudeCloakNativeInteractiveBetas = "claude-code-20250219,oauth-2025-04-20,interleaved-thinking-2025-05-14," +
		"context-management-2025-06-27,prompt-caching-scope-2026-01-05,per-turn-control-2026-07-01," +
		"mid-conversation-tool-changes-2026-07-01,tool-provenance-2026-10-26,thinking-token-count-2026-05-13," +
		"advanced-tool-use-2025-11-20,mid-conversation-system-clear-at-2026-08-21,effort-2025-11-24," +
		"thinking-binding-controls-2026-08-01,thinking-display-updates-2026-08-18," +
		"extended-cache-ttl-2025-04-11,cache-diagnosis-2026-04-07"

	pikewayClaudeCloakNativePrintBetas = "claude-code-20250219,oauth-2025-04-20,interleaved-thinking-2025-05-14," +
		"context-management-2025-06-27,prompt-caching-scope-2026-01-05,per-turn-control-2026-07-01," +
		"mid-conversation-tool-changes-2026-07-01,tool-provenance-2026-10-26,thinking-token-count-2026-05-13," +
		"mid-conversation-system-clear-at-2026-08-21,effort-2025-11-24,thinking-binding-controls-2026-08-01," +
		"extended-cache-ttl-2025-04-11,cache-diagnosis-2026-04-07"
)

func TestPikewayClaudeCloakWireHeaderCasing(t *testing.T) {
	input := http.Header{
		"X-Claude-Code-Prompt-Id":     {"p-1"},
		"X-Claude-Code-Request-Class": {"main"},
		"X-Claude-Code-Sandy-Plover":  {"[]"},
		"X-Claude-Code-Session-Id":    {"sess-1"},
		"X-App":                       {"cli"},
		"X-Stainless-Os":              {"MacOS"},
	}
	got := NormalizeClaudeCloakHeaderCasing(input, "https://api.anthropic.com/v1/messages?beta=true")
	for _, lower := range []string{"x-claude-code-prompt-id", "x-claude-code-request-class", "x-claude-code-sandy-plover"} {
		require.Contains(t, got, lower)
		require.Len(t, got, 6)
	}
	require.NotContains(t, got, "X-Claude-Code-Prompt-Id")
	require.NotContains(t, got, "X-Claude-Code-Request-Class")
	require.NotContains(t, got, "X-Claude-Code-Sandy-Plover")
	require.Equal(t, "sess-1", GetHeaderRaw(got, "X-Claude-Code-Session-Id"))
	require.Equal(t, "MacOS", GetHeaderRaw(got, "X-Stainless-OS"))
	require.Equal(t, "cli", GetHeaderRaw(got, "x-app"))

	// Input map and slices remain unmodified; mutating result does not affect input.
	xAppKey := "x-app"
	got[xAppKey][0] = "mutated"
	require.Equal(t, "cli", GetHeaderRaw(input, "X-App"))
	require.Contains(t, input, "X-Claude-Code-Prompt-Id")

	// Third-party gateways keep canonical casing.
	for _, customURL := range []string{
		"https://gateway.example.com/v1/messages",
		"https://api.anthropic.com.evil.example/v1/messages",
		"https://sub.api.anthropic.com/v1/messages",
	} {
		custom := NormalizeClaudeCloakHeaderCasing(input, customURL)
		require.Contains(t, custom, "X-Claude-Code-Prompt-Id")
		require.NotContains(t, custom, "x-claude-code-prompt-id")
	}

	// Duplicate spellings consolidate deterministically.
	dup := http.Header{"X-App": {"first"}, "x-app": {"second"}}
	consolidated := NormalizeClaudeCloakHeaderCasing(dup, "https://api.anthropic.com/v1/messages")
	require.Equal(t, []string{"first", "second"}, consolidated[xAppKey])
	require.NotContains(t, consolidated, "X-App")

	// Nil header returns nil.
	require.Nil(t, NormalizeClaudeCloakHeaderCasing(nil, "https://api.anthropic.com"))
}

func TestPikewayClaudeCloakMessagesHeaderOrderAndWriter(t *testing.T) {
	order := ClaudeCloakIDMessagesHeaderOrder()
	pos := func(name string) int {
		idx := slices.Index(order, name)
		require.GreaterOrEqual(t, idx, 0, "missing %s in order", name)
		return idx
	}
	require.Less(t, pos("X-Claude-Code-Session-Id"), pos("X-Stainless-Arch"))
	require.Less(t, pos("x-app"), pos("x-claude-code-prompt-id"))
	require.Less(t, pos("x-claude-code-prompt-id"), pos("x-claude-code-request-class"))
	require.Less(t, pos("x-claude-code-request-class"), pos("x-claude-code-sandy-plover"))
	require.Less(t, pos("x-claude-code-sandy-plover"), pos("x-client-request-id"))
	require.Equal(t, -1, slices.Index(order, "X-Claude-Code-Prompt-Id"))

	order[0] = "mutated"
	require.Equal(t, "Accept", ClaudeCloakIDMessagesHeaderOrder()[0])

	h := http.Header{
		"X-Claude-Code-Sandy-Plover":  {"[]"},
		"X-App":                       {"cli"},
		"X-Claude-Code-Prompt-Id":     {"p"},
		"X-Claude-Code-Session-Id":    {"s"},
		"X-Claude-Code-Request-Class": {"main"},
		"X-Client-Request-Id":         {"r"},
		"X-Custom-B":                  {"b"},
		"X-Custom-A":                  {"a"},
	}
	var names []string
	WriteClaudeCloakOrderedHeaders(h, "https://api.anthropic.com/v1/messages", func(name string, values []string) {
		names = append(names, name)
		require.Len(t, values, 1)
	})
	require.Equal(t, []string{
		"X-Claude-Code-Session-Id",
		"x-app",
		"x-claude-code-prompt-id",
		"x-claude-code-request-class",
		"x-claude-code-sandy-plover",
		"x-client-request-id",
		"X-Custom-A",
		"X-Custom-B",
	}, names)
	require.Contains(t, h, "X-Claude-Code-Prompt-Id", "writer must not mutate input header map")
	WriteClaudeCloakOrderedHeaders(h, "https://api.anthropic.com", nil)
}

func TestPikewayClaudeCloakNormalizeBetaOrder(t *testing.T) {
	for _, want := range []string{pikewayClaudeCloakNativeInteractiveBetas, pikewayClaudeCloakNativePrintBetas} {
		tokens := strings.Split(want, ",")
		slices.Reverse(tokens)
		shuffled := strings.Join(tokens, ", ")
		require.Equal(t, want, NormalizeClaudeCloakBetaOrder(shuffled))
		require.Equal(t, want, NormalizeClaudeCloakBetaOrder(NormalizeClaudeCloakBetaOrder(shuffled)))
	}

	// tool-provenance sits immediately ahead of thinking-token-count.
	reversedPair := "thinking-token-count-2026-05-13,tool-provenance-2026-10-26,advisor-tool-2026-03-01"
	require.Equal(t,
		"advisor-tool-2026-03-01,tool-provenance-2026-10-26,thinking-token-count-2026-05-13",
		NormalizeClaudeCloakBetaOrder(reversedPair),
	)

	// Unknown tokens follow canonical tokens in first-seen order; whitespace, blanks, and duplicates handled.
	require.Equal(t,
		"tool-provenance-2026-10-26,thinking-token-count-2026-05-13,custom-beta-b,custom-beta-a",
		NormalizeClaudeCloakBetaOrder(" custom-beta-b , thinking-token-count-2026-05-13,, custom-beta-a,tool-provenance-2026-10-26,custom-beta-b "),
	)
	require.Empty(t, NormalizeClaudeCloakBetaOrder(""))
	require.Empty(t, NormalizeClaudeCloakBetaOrder(" ,  , "))
}
