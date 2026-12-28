package protocol

import "strings"

// IsServerSearchCallID reports whether a custom_tool_call belongs to a search
// that xAI ran itself: xAI documents xs_ call IDs for X search and as_ for
// attachment search. The client has nothing to execute for such an item. Only
// xAI upstreams give these prefixes a meaning.
func IsServerSearchCallID(callID string) bool {
	return strings.HasPrefix(callID, "xs_") || strings.HasPrefix(callID, "as_")
}
