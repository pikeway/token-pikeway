package anthropic

import (
	"bytes"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// compaction.go recognizes the conversation-summary request of Claude Code.
// The client sends no marker field for it, so its fixed prompt is the evidence.

// claudeCodeCompactPreamble opens every variant of the Claude Code compact
// prompt and no other prompt it sends.
const claudeCodeCompactPreamble = "CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.\n\n"

// IsClaudeCodeCompaction reports whether body asks for a conversation summary:
// the compact prompt is in the last user message, or in a system message after
// it when a tool result came last.
func IsClaudeCodeCompaction(body []byte) bool {
	if !bytes.Contains(body, []byte("Respond with TEXT ONLY")) {
		return false
	}
	var closing []gjson.Result
	gjson.GetBytes(body, "messages").ForEach(func(_, message gjson.Result) bool {
		switch message.Get("role").String() {
		case "user":
			closing = append(closing[:0], message.Get("content"))
		case "system":
			if len(closing) > 0 {
				closing = append(closing, message.Get("content"))
			}
		}
		return true
	})
	return slices.ContainsFunc(closing, func(content gjson.Result) bool {
		if content.Type == gjson.String {
			return strings.HasPrefix(content.Str, claudeCodeCompactPreamble)
		}
		return content.IsArray() && slices.ContainsFunc(content.Array(), func(block gjson.Result) bool {
			return block.Get("type").String() == "text" && strings.HasPrefix(block.Get("text").String(), claudeCodeCompactPreamble)
		})
	})
}
