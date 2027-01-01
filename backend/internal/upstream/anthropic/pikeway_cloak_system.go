package anthropic

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

const (
	pikewayClaudeCloakCLIIdentityText = "You are Claude Code, Anthropic's official CLI for Claude."
	pikewayClaudeCloakBillingPrefix   = "x-anthropic-billing-header:"
)

var pikewayClaudeCloakLegacySystemModels = map[string]struct{}{
	"claude-3-5-haiku-20241022":  {},
	"claude-3-5-haiku-latest":    {},
	"claude-3-7-sonnet-20250219": {},
	"claude-3-7-sonnet-latest":   {},
	"claude-haiku-4-5":           {},
	"claude-haiku-4-5-20251001":  {},
	"claude-opus-4":              {},
	"claude-opus-4-20250514":     {},
	"claude-opus-4-1":            {},
	"claude-opus-4-1-20250805":   {},
	"claude-opus-4-5":            {},
	"claude-opus-4-5-20251101":   {},
	"claude-opus-4-6":            {},
	"claude-opus-4-7":            {},
	"claude-sonnet-4":            {},
	"claude-sonnet-4-20250514":   {},
	"claude-sonnet-4-5":          {},
	"claude-sonnet-4-5-20250929": {},
	"claude-sonnet-4-6":          {},
}

// pikeway_cloak_system.go ports CLIProxyAPI commit 14dc4e05a0
// (claude_executor_cloaking.go and claude_executor_tokens.go): OAuth requests
// relocate caller system blocks out of top-level system into conversation
// messages (or keep them in top-level system when advisor results would shift),
// using the identical positional mapping on Messages and count_tokens.

type pikewayClaudeCloakSysBlock struct {
	text  string
	rawCC string
}

// RelocateOAuthCallerSystem applies CPA's OAuth caller-system relocation policy
// identically for Messages and /v1/messages/count_tokens bodies
// (keepCallerSystemTopLevel=false, non-strict mode):
//   - Top-level `system` is absent: body returned unchanged.
//   - Array system blocks with a non-text `type` (after trimming) return the
//     original body and a non-nil error so caller instructions are never
//     silently dropped. Blank texts, `x-anthropic-billing-header:` attribution
//     blocks, and the exact Claude Code CLI identity sentence are not forwarded.
//   - When no forwardable caller blocks remain: top-level `system` is deleted.
//   - When messages history contains an advisor call/result (server_tool_use
//     name "advisor", advisor_tool_result, or advisor_redacted_result): caller
//     blocks stay in top-level `system` as a rebuilt array and `messages` is
//     untouched, avoiding index shifts bound to encrypted advisor payloads.
//   - For legacy models (claudeLegacySystemReminderModels in source, matched
//     after lowercasing, trimming, and stripping vendor/ prefix): each block is
//     wrapped as `<system-reminder>\n...\n</system-reminder>` and prepended into
//     the first user message after leading tool_result blocks. Array content
//     deduplicates identical reminder texts already present; string content is
//     converted to [reminder..., userTextBlock].
//   - For other models: one `{"role":"system","content":[<block>]}` message per
//     forwarded block is inserted immediately after the first user message's
//     leading run of consecutive user messages (firstUserIdx+1 skipping user
//     roles), NOT prepended into the user turn. Insertion is idempotent when
//     the same system turns already follow.
//
// Cache markers: outside explicit prompt-cache mode
// (prompt_cache_options.mode == "explicit", case-insensitive), inserted
// role=system blocks and advisor-retained top-level blocks get
// `cache_control:{"type":"ephemeral"}` while prepended `<system-reminder>`
// blocks carry none. In explicit mode, a block's original raw `cache_control`
// is reused only when it is an object of type "ephemeral" (preserving ttl and
// scope); otherwise cache_control is omitted.
// Unchanged edits and malformed/non-object bodies return the original slice.
// On sjson write errors, the original input body and the error are returned.
func RelocateOAuthCallerSystem(body []byte) ([]byte, error) {
	if len(body) == 0 || !gjson.ValidBytes(body) || !wirejson.ParseView(body).IsObject() {
		return body, nil
	}
	system := wirejson.ParseView(body).Get("system")
	if !system.Exists() {
		return body, nil
	}
	if system.IsArray() {
		idx := 0
		var typeErr error
		system.ForEach(func(_, part gjson.Result) bool {
			blockType := strings.TrimSpace(part.Get("type").String())
			if blockType != "text" {
				typeErr = fmt.Errorf("anthropic OAuth system relocation: system.%d.type must be text, got %q", idx, blockType)
				return false
			}
			idx++
			return true
		})
		if typeErr != nil {
			return body, typeErr
		}
	}

	blocks := pikewayClaudeCloakCollectSysBlocks(system)
	isExplicit := pikewayClaudeCloakExplicitCacheMode(body)
	if len(blocks) == 0 {
		out, err := sjson.DeleteBytes(body, "system")
		if err != nil {
			return body, fmt.Errorf("anthropic OAuth system relocation: delete empty system: %w", err)
		}
		return out, nil
	}

	if pikewayClaudeCloakHasAdvisorHistory(body) {
		rawBlocks := make([]string, 0, len(blocks))
		for _, b := range blocks {
			rawBlocks = append(rawBlocks, pikewayClaudeCloakForwardSysBlockJSON(b, isExplicit))
		}
		out, err := sjson.SetRawBytes(body, "system", []byte("["+strings.Join(rawBlocks, ",")+"]"))
		if err != nil {
			return body, fmt.Errorf("anthropic OAuth system relocation: set advisor system: %w", err)
		}
		return out, nil
	}

	out, err := sjson.DeleteBytes(body, "system")
	if err != nil {
		return body, fmt.Errorf("anthropic OAuth system relocation: delete system: %w", err)
	}
	if pikewayClaudeCloakUsesLegacySystemReminder(out) {
		return pikewayClaudeCloakPrependSysReminders(out, blocks, isExplicit), nil
	}
	return pikewayClaudeCloakInsertMidSystemMessages(out, blocks, isExplicit), nil
}

func pikewayClaudeCloakCollectSysBlocks(system gjson.Result) []pikewayClaudeCloakSysBlock {
	var blocks []pikewayClaudeCloakSysBlock
	appendText := func(text, rawCC string) {
		if strings.TrimSpace(text) == "" ||
			strings.HasPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), pikewayClaudeCloakBillingPrefix) ||
			text == pikewayClaudeCloakCLIIdentityText {
			return
		}
		blocks = append(blocks, pikewayClaudeCloakSysBlock{text: text, rawCC: rawCC})
	}
	if system.Type == gjson.String {
		appendText(system.String(), "")
		return blocks
	}
	if system.IsArray() {
		system.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").String() == "text" {
				rawCC := ""
				if cc := item.Get("cache_control"); cc.Exists() && cc.Type != gjson.Null && cc.IsObject() && cc.Get("type").Type == gjson.String && cc.Get("type").String() == "ephemeral" {
					rawCC = cc.Raw
				}
				appendText(item.Get("text").String(), rawCC)
			}
			return true
		})
	}
	return blocks
}

func pikewayClaudeCloakExplicitCacheMode(body []byte) bool {
	mode := gjson.GetBytes(body, "prompt_cache_options.mode").String()
	return strings.EqualFold(strings.TrimSpace(mode), "explicit")
}

func pikewayClaudeCloakUsesLegacySystemReminder(body []byte) bool {
	model := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "model").String()))
	if slash := strings.LastIndexByte(model, '/'); slash >= 0 {
		model = model[slash+1:]
	}
	_, legacy := pikewayClaudeCloakLegacySystemModels[model]
	return legacy
}

func pikewayClaudeCloakForwardSysBlockJSON(b pikewayClaudeCloakSysBlock, isExplicit bool) string {
	if isExplicit {
		if b.rawCC != "" {
			return `{"type":"text","text":` + string(pikewayClaudeCloakJSONString(b.text)) + `,"cache_control":` + b.rawCC + `}`
		}
		return pikewayClaudeCloakTextBlockJSON(b.text)
	}
	return `{"type":"text","text":` + string(pikewayClaudeCloakJSONString(b.text)) + `,"cache_control":{"type":"ephemeral"}}`
}

func pikewayClaudeCloakReminderWrap(text string) string {
	var b strings.Builder
	_, _ = b.WriteString("<system-reminder>\n")
	_, _ = b.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		_ = b.WriteByte('\n')
	}
	_, _ = b.WriteString("</system-reminder>")
	return b.String()
}

func pikewayClaudeCloakReminderBlockJSON(b pikewayClaudeCloakSysBlock, isExplicit bool) string {
	reminderText := pikewayClaudeCloakReminderWrap(b.text)
	if isExplicit && b.rawCC != "" {
		return `{"type":"text","text":` + string(pikewayClaudeCloakJSONString(reminderText)) + `,"cache_control":` + b.rawCC + `}`
	}
	return pikewayClaudeCloakTextBlockJSON(reminderText)
}

func pikewayClaudeCloakPrependSysReminders(body []byte, blocks []pikewayClaudeCloakSysBlock, isExplicit bool) []byte {
	firstUserIdx := pikewayClaudeCloakFirstUserMessageIndex(body)
	if firstUserIdx < 0 || len(blocks) == 0 {
		return body
	}
	contentPath := fmt.Sprintf("messages.%d.content", firstUserIdx)
	content := wirejson.ParseView(body).Get(contentPath)
	if content.IsArray() {
		contentBlocks := content.Array()
		existing := make(map[string]int, len(contentBlocks))
		for _, block := range contentBlocks {
			if block.Get("type").String() == "text" {
				existing[block.Get("text").String()]++
			}
		}
		reminderBlocks := make([]string, 0, len(blocks))
		for _, b := range blocks {
			reminderText := pikewayClaudeCloakReminderWrap(b.text)
			if existing[reminderText] > 0 {
				existing[reminderText]--
				continue
			}
			reminderBlocks = append(reminderBlocks, pikewayClaudeCloakReminderBlockJSON(b, isExplicit))
		}
		if len(reminderBlocks) == 0 {
			return body
		}
		insertAt := 0
		for insertAt < len(contentBlocks) && contentBlocks[insertAt].Get("type").String() == "tool_result" {
			insertAt++
		}
		rawBlocks := make([]string, 0, len(contentBlocks)+len(reminderBlocks))
		for idx, block := range contentBlocks {
			if idx == insertAt {
				rawBlocks = append(rawBlocks, reminderBlocks...)
			}
			rawBlocks = append(rawBlocks, block.Raw)
		}
		if insertAt == len(contentBlocks) {
			rawBlocks = append(rawBlocks, reminderBlocks...)
		}
		updated, err := sjson.SetRawBytes(body, contentPath, []byte("["+strings.Join(rawBlocks, ",")+"]"))
		if err != nil {
			return body
		}
		return updated
	}
	if content.Type == gjson.String {
		rawBlocks := make([]string, 0, len(blocks)+1)
		for _, b := range blocks {
			rawBlocks = append(rawBlocks, pikewayClaudeCloakReminderBlockJSON(b, isExplicit))
		}
		rawBlocks = append(rawBlocks, pikewayClaudeCloakTextBlockJSON(content.String()))
		updated, err := sjson.SetRawBytes(body, contentPath, []byte("["+strings.Join(rawBlocks, ",")+"]"))
		if err != nil {
			return body
		}
		return updated
	}
	return body
}

func pikewayClaudeCloakInsertMidSystemMessages(body []byte, blocks []pikewayClaudeCloakSysBlock, isExplicit bool) []byte {
	firstUserIdx := pikewayClaudeCloakFirstUserMessageIndex(body)
	if firstUserIdx < 0 || len(blocks) == 0 {
		return body
	}
	messages := wirejson.ParseView(body).Get("messages")
	if !messages.IsArray() {
		return body
	}
	messageBlocks := messages.Array()
	insertAt := firstUserIdx + 1
	for insertAt < len(messageBlocks) && messageBlocks[insertAt].Get("role").String() == "user" {
		insertAt++
	}
	if len(messageBlocks)-insertAt >= len(blocks) {
		matches := true
		for idx, block := range blocks {
			msg := messageBlocks[insertAt+idx]
			if msg.Get("role").String() != "system" || pikewayClaudeCloakSysMsgContentText(msg.Get("content")) != block.text {
				matches = false
				break
			}
		}
		if matches {
			return body
		}
	}
	systemMessages := make([]string, 0, len(blocks))
	for _, block := range blocks {
		systemMessages = append(systemMessages, `{"role":"system","content":[`+pikewayClaudeCloakForwardSysBlockJSON(block, isExplicit)+`]}`)
	}
	rawMessages := make([]string, 0, len(messageBlocks)+len(systemMessages))
	for idx, message := range messageBlocks {
		if idx == insertAt {
			rawMessages = append(rawMessages, systemMessages...)
		}
		rawMessages = append(rawMessages, message.Raw)
	}
	if insertAt == len(messageBlocks) {
		rawMessages = append(rawMessages, systemMessages...)
	}
	updated, err := sjson.SetRawBytes(body, "messages", []byte("["+strings.Join(rawMessages, ",")+"]"))
	if err != nil {
		return body
	}
	return updated
}

func pikewayClaudeCloakSysMsgContentText(content gjson.Result) string {
	if content.Type == gjson.String {
		return content.String()
	}
	if !content.IsArray() {
		return ""
	}
	var parts []string
	content.ForEach(func(_, block gjson.Result) bool {
		if block.Get("type").String() == "text" {
			parts = append(parts, block.Get("text").String())
		}
		return true
	})
	return strings.Join(parts, "\n\n")
}

func pikewayClaudeCloakHasAdvisorHistory(body []byte) bool {
	messages := wirejson.ParseView(body).Get("messages")
	if !messages.IsArray() {
		return false
	}
	for _, msg := range messages.Array() {
		content := msg.Get("content")
		if content.IsArray() {
			for _, block := range content.Array() {
				switch block.Get("type").String() {
				case "advisor_tool_result", "advisor_redacted_result":
					return true
				case "server_tool_use":
					if block.Get("name").String() == "advisor" {
						return true
					}
				case "tool_result":
					inner := block.Get("content")
					if inner.IsArray() {
						for _, b := range inner.Array() {
							if b.Get("type").String() == "advisor_redacted_result" {
								return true
							}
						}
					} else if inner.IsObject() {
						if inner.Get("type").String() == "advisor_redacted_result" {
							return true
						}
					}
				}
			}
		} else if content.IsObject() {
			blockType := content.Get("type").String()
			if blockType == "advisor_tool_result" || blockType == "advisor_redacted_result" {
				return true
			}
		}
	}
	return false
}
