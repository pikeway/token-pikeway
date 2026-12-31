package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	logger "github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
	infraerrors "github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	wire "github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// claude_oauth_body.go normalizes OAuth request bodies, system instructions,
// metadata, and cache markers.
// OAuth request preparation replaces recognizable client identity text and can
// rebuild the system prompt as configured Claude blocks. Migrated client
// instructions become joined text in an injected message block, with one
// selected cache marker attached to that same block. Other client system
// markers lose their separate positions during this conversion.
//
// Raw JSON field edits retain the surrounding request's layout. Configuration
// distinguishes invalid JSON from an empty block list, with the latter
// selecting defaults; disabled or blank configured blocks are skipped. Cache
// handling then removes thinking-block markers and reduces block markers in a
// defined priority order. These edits are best effort, so callers can receive
// partially normalized bodies when an individual JSON mutation fails.

// ClaudeFableOAuthSystemPromptBlocks supplies billing and Claude Code identity
// blocks for models matching the Fable selector. The template omits the general
// expansion; RewriteSystemForNonClaudeCodeWithPromptBlocks can still migrate
// eligible client instructions into history.
const ClaudeFableOAuthSystemPromptBlocks = `[
	{"type":"text","text":"{billing_header}"},
	{"type":"text","text":"{claude_code_system_prompt}"}
]`

// Byte markers let EnforceCacheControlLimit skip structural scans.
var (
	cacheControlKeyBytes   = []byte(`"cache_control"`)
	thinkingBlockTypeBytes = []byte(`"thinking"`)
	cacheTTL1hBytes        = []byte(`"1h"`)
	jsonUnicodeEscapeBytes = []byte(`\u`)
)

// AnthropicCacheControlPayload encodes an optional lifetime for an ephemeral
// marker.
type AnthropicCacheControlPayload struct {
	Type string `json:"type"`          // cache directive type
	TTL  string `json:"ttl,omitempty"` // optional duration text
}

// AnthropicSystemTextBlockPayload represents system text with an optional cache
// marker.
type AnthropicSystemTextBlockPayload struct {
	Type         string                        `json:"type"`                    // content block type
	Text         string                        `json:"text"`                    // system instruction text
	CacheControl *AnthropicCacheControlPayload `json:"cache_control,omitempty"` // nil omits marker
}

// AnthropicMetadataPayload encodes the user identity string in request
// metadata.
type AnthropicMetadataPayload struct {
	UserID string `json:"user_id"` // encoded client identity
}

// ClaudeOAuthNormalizeOptions selects optional identity insertion.
type ClaudeOAuthNormalizeOptions struct {
	// InjectMetadata and MetadataUserID jointly enable absent-identity insertion
	// in NormalizeClaudeOAuthRequestBody. Existing nonempty string identity takes
	// precedence over the supplied candidate.
	InjectMetadata bool   // identity insertion flag
	MetadataUserID string // candidate identity text
}

// ClaudeOAuthSystemPromptBlockConfig describes one configurable text template
// and cache marker.
type ClaudeOAuthSystemPromptBlockConfig struct {
	// Enabled selects whether BuildClaudeOAuthSystemPromptBlocksJSON includes this
	// block; nil means enabled, while settings validation still checks disabled
	// blocks.
	Enabled *bool `json:"enabled,omitempty"` // optional inclusion switch
	// Type defaults to text after trimming. Settings validation rejects other
	// kinds for every block; rendering checks the kind of included blocks.
	Type string `json:"type,omitempty"` // configured block kind
	Text string `json:"text,omitempty"` // expandable instruction template
	// CacheControl accepts omitted, null, false, true, or object JSON; true
	// creates the default ephemeral marker during block rendering.
	CacheControl json.RawMessage `json:"cache_control,omitempty"` // raw marker configuration
}

// ClaudeOAuthSystemPromptBlocksEnvelope wraps ordered block configuration for
// object-form settings input.
type ClaudeOAuthSystemPromptBlocksEnvelope struct {
	// Blocks supplies render order; an empty decoded list selects defaults in
	// BuildClaudeOAuthSystemPromptBlocksJSON, while a nonempty disabled list stays
	// empty.
	Blocks []ClaudeOAuthSystemPromptBlockConfig `json:"blocks"` // ordered block configurations
}

// CacheControlPath pairs a removable cache path with its success log.
type CacheControlPath struct {
	Path string // sjson deletion path
	Log  string // successful removal message
}

// cacheControlTarget borrows a marker and its owning block for span edits.
type cacheControlTarget struct {
	parent gjson.Result
	cc     gjson.Result
	log    string
}

// SanitizeSystemText replaces each occurrence of the canonical OpenCode
// identity sentence with the trimmed Claude Code banner. Empty input stays
// empty, and all surrounding client text remains in the returned string.
func SanitizeSystemText(text string) string {
	if text == "" {
		return text
	}
	// Restrict identity replacement to the full known OpenCode sentence so
	// surrounding application instructions retain their supplied text during this
	// compatibility rewrite.
	text = strings.ReplaceAll(
		text,
		"You are OpenCode, the best coding agent on the planet.",
		strings.TrimSpace(ClaudeCodeSystemPrompt),
	)
	return text
}

// MarshalAnthropicSystemTextBlockWithCacheControl encodes a text block and an
// optional supplied cache value. Nil omits cache_control, while values that
// encoding/json cannot marshal return an error to the builder.
func MarshalAnthropicSystemTextBlockWithCacheControl(text string, cacheControl any) ([]byte, error) {
	block := map[string]any{
		"type": "text",
		"text": text,
	}
	if cacheControl != nil {
		block["cache_control"] = cacheControl
	}
	return json.Marshal(block)
}

// MarshalAnthropicMetadata encodes userID as the metadata object's user_id
// string.
func MarshalAnthropicMetadata(userID string) ([]byte, error) {
	return json.Marshal(AnthropicMetadataPayload{UserID: userID})
}

// BuildJSONArrayRaw joins supplied encoded items into a JSON array, returning
// [] for no items. Callers provide complete valid JSON values because this
// helper copies bytes without validating or re-encoding them.
func BuildJSONArrayRaw(items [][]byte) []byte {
	if len(items) == 0 {
		return []byte("[]")
	}

	total := 2
	for _, item := range items {
		total += len(item)
	}
	total += len(items) - 1

	buf := make([]byte, 0, total)
	buf = append(buf, '[')
	for i, item := range items {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, item...)
	}
	buf = append(buf, ']')
	return buf
}

// SetJSONValueBytes sets path through sjson's ordinary value encoding and
// returns whether that edit succeeded. An error returns the supplied body and
// false, leaving recovery decisions with its caller.
func SetJSONValueBytes(body []byte, path string, value any) ([]byte, bool) {
	// Normalizers advance their working bytes only on a true result, so a failed
	// value edit leaves prior successful request normalization in place.
	next, err := sjson.SetBytes(body, path, value)
	if err != nil {
		return body, false
	}
	return next, true
}

// SetJSONRawBytes installs raw JSON at path and reports success. Callers
// validate raw before supplying it; an edit failure returns the supplied body
// and false for the normalization caller.
func SetJSONRawBytes(body []byte, path string, raw []byte) ([]byte, bool) {
	// Raw edits carry serialized blocks into an existing request; failed insertion
	// returns false so callers can retain their current body or choose recovery.
	next, err := sjson.SetRawBytes(body, path, raw)
	if err != nil {
		return body, false
	}
	return next, true
}

// DeleteJSONPathBytes removes path and reports whether sjson accepted the edit.
// An error returns the supplied body and false; success does not distinguish an
// absent path from a deleted value.
func DeleteJSONPathBytes(body []byte, path string) ([]byte, bool) {
	// Marker-limit callers collect and recheck paths before using a successful
	// deletion to reduce excess. Generic callers cannot infer that a field existed
	// from the success flag alone.
	next, err := sjson.DeleteBytes(body, path)
	if err != nil {
		return body, false
	}
	return next, true
}

// NormalizeClaudeOAuthSystemBody rewrites recognized identity text in string or
// array system content, with failed edits retaining their text. Cache markers
// stay: they are either the client's own breakpoints or part of the injected
// prompt, and EnforceCacheControlLimit bounds their number afterwards.
func NormalizeClaudeOAuthSystemBody(body []byte) ([]byte, bool) {
	if len(body) == 0 || !bytes.Contains(body, []byte("system")) {
		return body, false
	}
	sys := parseAnthropicBodyView(body).Get("system")
	if !sys.Exists() {
		return body, false
	}
	switch {
	case sys.Type == gjson.String:
		sanitized := SanitizeSystemText(sys.String())
		if sanitized != sys.String() {
			if next, ok := applyAnthropicSpanEdits(body, sys, wirejson.EncodeJSONStringRaw(sanitized)); ok {
				return next, true
			}
		}
	case sys.IsArray():
		var edits []wirejson.SpanEdit
		sys.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").String() != "text" {
				return true
			}
			textResult := item.Get("text")
			if !textResult.Exists() || textResult.Type != gjson.String {
				return true
			}
			if sanitized := SanitizeSystemText(textResult.String()); sanitized != textResult.String() {
				if edit, ok := wirejson.NewSpanEdit(textResult, wirejson.EncodeJSONStringRaw(sanitized)); ok {
					edits = append(edits, edit)
				}
			}
			return true
		})
		if len(edits) > 0 {
			if next, ok := wirejson.ApplySpanEdits(body, edits); ok {
				return next, true
			}
		}
	}
	return body, false
}

// EnsureClaudeOAuthMetadataUserID supplies userID when usable existing metadata
// identity is absent. Blank supplied IDs leave the body unchanged, and a
// nonempty string user_id in an object takes precedence.
//
// Missing, null, or nonobject metadata is replaced by a metadata object; an
// existing object gains only the user_id field so other attributes survive.
// Whitespace-only existing IDs are treated as nonempty. Each path reports
// successful writes through the boolean, while serialization or field-update
// failure returns the supplied body and false.
func EnsureClaudeOAuthMetadataUserID(body []byte, userID string) ([]byte, bool) {
	if strings.TrimSpace(userID) == "" {
		return body, false
	}

	// Retain usable object identity before choosing a replacement representation.
	// Filling object user_id keeps other metadata attributes, whereas missing or
	// nonobject metadata is replaced as one object.
	metadata := gjson.GetBytes(body, "metadata")
	if !metadata.Exists() || metadata.Type == gjson.Null {
		raw, err := MarshalAnthropicMetadata(userID)
		if err != nil {
			return body, false
		}
		return SetJSONRawBytes(body, "metadata", raw)
	}

	trimmedRaw := strings.TrimSpace(metadata.Raw)
	if strings.HasPrefix(trimmedRaw, "{") {
		existing := metadata.Get("user_id")
		if existing.Exists() && existing.Type == gjson.String && existing.String() != "" {
			return body, false
		}
		return SetJSONValueBytes(body, "metadata.user_id", userID)
	}

	raw, err := MarshalAnthropicMetadata(userID)
	if err != nil {
		return body, false
	}
	return SetJSONRawBytes(body, "metadata", raw)
}

// NormalizeClaudeOAuthRequestBody applies OAuth system normalization, metadata
// options, and absent-field defaults to body. Empty body returns directly.
// Absent tools, temperature, and max_tokens receive [], 1, and 128000;
// supplied values and existing context_management remain available.
//
// Exact enabled or adaptive thinking can supply context management, which final
// beta sanitization may later remove. A missing or empty tools array also makes
// tool_choice removable, while nonempty tools retain that choice for tool-name
// rewriting. JSON edit failures keep the affected field, and a body with no
// successful modification is returned as supplied.
func NormalizeClaudeOAuthRequestBody(body []byte, opts ClaudeOAuthNormalizeOptions) []byte {
	if len(body) == 0 {
		return body
	}

	out := body
	modified := false

	if next, changed := NormalizeClaudeOAuthSystemBody(out); changed {
		out = next
		modified = true
	}

	if !gjson.GetBytes(out, "tools").Exists() {
		if next, ok := SetJSONRawBytes(out, "tools", []byte("[]")); ok {
			out = next
			modified = true
		}
	}

	if opts.InjectMetadata && opts.MetadataUserID != "" {
		if next, changed := EnsureClaudeOAuthMetadataUserID(out, opts.MetadataUserID); changed {
			out = next
			modified = true
		}
	}

	if !gjson.GetBytes(out, "temperature").Exists() {
		if next, ok := SetJSONValueBytes(out, "temperature", 1); ok {
			out = next
			modified = true
		}
	}

	if !gjson.GetBytes(out, "max_tokens").Exists() {
		if next, ok := SetJSONValueBytes(out, "max_tokens", 128000); ok {
			out = next
			modified = true
		}
	}

	// Thinking defaults add context management before the final Header is known.
	// Later beta sanitation applies provider overrides to decide whether this
	// extension can remain, keeping normalization and final capability selection
	// ordered.
	if !gjson.GetBytes(out, "context_management").Exists() {
		thinkingType := gjson.GetBytes(out, "thinking.type").String()
		if thinkingType == "enabled" || thinkingType == "adaptive" {
			const cmDefault = `{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]}`
			if next, ok := SetJSONRawBytes(out, "context_management", []byte(cmDefault)); ok {
				out = next
				modified = true
			}
		}
	}

	// An empty or nonarray tools value cannot supply a declared tool for
	// tool_choice. Remove that selector here; nonempty declarations remain available
	// for ApplyToolNameRewriteToBody to rewrite named choices with their tools.
	rootView := parseAnthropicBodyView(out)
	toolsView := rootView.Get("tools")
	if !toolsView.IsArray() || !toolsView.Get("0").Exists() {
		if rootView.Get("tool_choice").Exists() {
			if next, ok := DeleteJSONPathBytes(out, "tool_choice"); ok {
				out = next
				modified = true
			}
		}
	}

	if !modified {
		return body
	}

	return out
}

// BuildStableSessionSeed joins provider ID, client discriminator, and first
// user text for a repeatable metadata seed. Equal inputs produce equal seeds;
// callers choose the discriminator and keep that value and the opening text
// consistent when later turns need the same identity.
func BuildStableSessionSeed(providerID int64, clientDiscriminator, firstUserText string) string {
	var b strings.Builder
	_, _ = b.WriteString(strconv.FormatInt(providerID, 10))
	_, _ = b.WriteString("::")
	_, _ = b.WriteString(clientDiscriminator)
	_, _ = b.WriteString("::")
	_, _ = b.WriteString(firstUserText)
	return b.String()
}

// NormalizeSystemParam decodes json.RawMessage into the ordinary JSON value
// representation. Other inputs pass through, while empty or invalid raw JSON
// returns nil for callers that switch on system shape.
func NormalizeSystemParam(system any) any {
	raw, ok := system.(json.RawMessage)
	if !ok {
		return system
	}
	if len(raw) == 0 {
		return nil
	}
	var parsed any
	// Consumers switch on the normalized system value; failed raw decoding
	// therefore selects their nil-input path, including identity-only prompt
	// injection and empty instruction extraction.
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	return parsed
}

// HasClaudeCodePrefix reports an exact recognized banner at text's start.
func HasClaudeCodePrefix(text string) bool {
	for _, prefix := range ClaudeCodePromptPrefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

// ClaudeOAuthSystemPromptBlocksForModel selects the fixed Fable template when
// model contains fable, ignoring case. Other models keep configured text as
// supplied, leaving configuration decoding to the block builder.
func ClaudeOAuthSystemPromptBlocksForModel(model, configured string) string {
	if IsAnthropicFableModel(model) {
		return ClaudeFableOAuthSystemPromptBlocks
	}
	return configured
}

// DefaultClaudeOAuthExpansionPrompt trims a configured expansion or returns the
// built-in prompt when empty. The returned text is used by both default blocks
// and expansion placeholders in configured blocks.
func DefaultClaudeOAuthExpansionPrompt(expansionPrompt string) string {
	expansionPrompt = strings.TrimSpace(expansionPrompt)
	if expansionPrompt == "" {
		return ClaudeCodeSystemPromptExpansion
	}
	return expansionPrompt
}

// ParseClaudeOAuthSystemPromptBlocksConfig decodes an array or an envelope
// containing blocks. Blank input returns nil without error; malformed JSON
// returns its decode error, and an envelope may contain no blocks.
func ParseClaudeOAuthSystemPromptBlocksConfig(raw string) ([]ClaudeOAuthSystemPromptBlockConfig, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if strings.HasPrefix(raw, "[") {
		var blocks []ClaudeOAuthSystemPromptBlockConfig
		if err := json.Unmarshal([]byte(raw), &blocks); err != nil {
			return nil, err
		}
		return blocks, nil
	}
	var envelope ClaudeOAuthSystemPromptBlocksEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return nil, err
	}
	return envelope.Blocks, nil
}

// DecodeClaudeOAuthSystemPromptCacheControl interprets blank, null, or false as
// no marker and true as the default ephemeral object. Object JSON passes
// through after decoding; other shapes and malformed JSON return errors.
func DecodeClaudeOAuthSystemPromptCacheControl(raw json.RawMessage) (any, error) {
	// Boolean cache settings are configuration shorthand: true expands to an
	// ephemeral marker, while false and null omit the field before system block
	// serialization.
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("false")) {
		return nil, nil
	}
	if bytes.Equal(trimmed, []byte("true")) {
		return map[string]string{
			"type": "ephemeral",
			"ttl":  DefaultCacheControlTTL,
		}, nil
	}
	var value any
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, err
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, fmt.Errorf("cache_control must be boolean, null, or object")
	}
	return value, nil
}

// ExpandClaudeOAuthSystemPromptTextTemplate replaces recognized billing,
// version, fingerprint, identity, and expansion placeholders. Empty text
// returns empty, a blank expansion selects the default, and unknown placeholder
// text remains literal.
func ExpandClaudeOAuthSystemPromptTextTemplate(body []byte, text string, expansionPrompt string) (string, error) {
	if text == "" {
		return "", nil
	}
	expansionPrompt = DefaultClaudeOAuthExpansionPrompt(expansionPrompt)
	billingText, err := BuildBillingAttributionText(body, CLIVersion())
	if err != nil {
		return "", err
	}
	fp := ComputeClaudeCodeFingerprint(body, CLIVersion())
	replacer := strings.NewReplacer(
		"{billing_header}", billingText,
		"{cc_version}", CLIVersion(),
		"{fp}", fp,
		"{claude_code_system_prompt}", ClaudeCodeSystemPrompt,
		"{claude_code_expansion_prompt}", expansionPrompt,
	)
	return replacer.Replace(text), nil
}

// DefaultClaudeOAuthSystemPromptBlockConfig returns enabled billing, identity,
// and expansion blocks in that order. The expansion owns default cache control;
// all enabled pointers refer to the same locally created boolean.
func DefaultClaudeOAuthSystemPromptBlockConfig() []ClaudeOAuthSystemPromptBlockConfig {
	enabled := true
	return []ClaudeOAuthSystemPromptBlockConfig{
		{
			Enabled: &enabled,
			Type:    "text",
			Text:    "{billing_header}",
		},
		{
			Enabled: &enabled,
			Type:    "text",
			Text:    "{claude_code_system_prompt}",
		},
		{
			Enabled: &enabled,
			Type:    "text",
			Text:    "{claude_code_expansion_prompt}",
			CacheControl: json.RawMessage(
				fmt.Sprintf(`{"type":"ephemeral","ttl":%q}`, DefaultCacheControlTTL),
			),
		},
	}
}

// BuildClaudeOAuthSystemPromptBlocksJSON renders configured text blocks into
// complete JSON objects. A missing or empty decoded block list selects
// defaults, while malformed configuration returns an error before any blocks
// are produced.
//
// Disabled blocks and blank expanded text are omitted in supplied order.
// Missing types become text; unsupported types and invalid cache control return
// indexed errors. Cache control is decoded after expansion, so a blank block is
// skipped before its cache payload is examined. The returned list is ready for
// BuildJSONArrayRaw.
func BuildClaudeOAuthSystemPromptBlocksJSON(body []byte, expansionPrompt string, blocksConfig string) ([][]byte, error) {
	blocks, err := ParseClaudeOAuthSystemPromptBlocksConfig(blocksConfig)
	if err != nil {
		return nil, err
	}
	// An empty parsed list selects defaults. A nonempty configuration can render
	// zero blocks when all its entries are disabled or their expanded text is
	// blank.
	if len(blocks) == 0 {
		blocks = DefaultClaudeOAuthSystemPromptBlockConfig()
	}

	items := make([][]byte, 0, len(blocks))
	for i, block := range blocks {
		if block.Enabled != nil && !*block.Enabled {
			continue
		}
		blockType := strings.TrimSpace(block.Type)
		if blockType == "" {
			blockType = "text"
		}
		if blockType != "text" {
			return nil, fmt.Errorf("system block %d type %q is not supported", i, block.Type)
		}
		text, err := ExpandClaudeOAuthSystemPromptTextTemplate(body, block.Text, expansionPrompt)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		cacheControl, err := DecodeClaudeOAuthSystemPromptCacheControl(block.CacheControl)
		if err != nil {
			return nil, fmt.Errorf("system block %d cache_control: %w", i, err)
		}
		raw, err := MarshalAnthropicSystemTextBlockWithCacheControl(text, cacheControl)
		if err != nil {
			return nil, err
		}
		items = append(items, raw)
	}
	return items, nil
}

// ValidateClaudeOAuthSystemPromptBlocksConfig checks parseability, supported
// text types, and cache-control shapes for settings input. Blank input
// succeeds, and invalid configuration becomes a BadRequest; disabled blocks
// still undergo type and cache validation.
func ValidateClaudeOAuthSystemPromptBlocksConfig(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	blocks, err := ParseClaudeOAuthSystemPromptBlocksConfig(raw)
	if err != nil {
		return infraerrors.BadRequest("INVALID_CLAUDE_OAUTH_SYSTEM_PROMPT_BLOCKS", "claude oauth system prompt blocks must be valid JSON")
	}
	for i, block := range blocks {
		blockType := strings.TrimSpace(block.Type)
		if blockType == "" {
			blockType = "text"
		}
		if blockType != "text" {
			return infraerrors.BadRequest("INVALID_CLAUDE_OAUTH_SYSTEM_PROMPT_BLOCKS", fmt.Sprintf("system block %d type must be text", i))
		}
		if _, err := DecodeClaudeOAuthSystemPromptCacheControl(block.CacheControl); err != nil {
			return infraerrors.BadRequest("INVALID_CLAUDE_OAUTH_SYSTEM_PROMPT_BLOCKS", fmt.Sprintf("system block %d cache_control is invalid", i))
		}
	}
	return nil
}

// ExtractSystemTextAndCacheControl gathers system text and the cache marker
// selected for message migration. A string is trimmed; arrays join nonblank
// string text fields in order, accepting fields from any map block type.
//
// The last nonnil cache_control attached to an included text item becomes the
// returned marker. It remains the supplied object, so callers should treat
// shared maps as immutable during serialization. Unsupported system shapes
// return empty text and nil, and earlier block-specific markers cannot all fit
// on the single migrated message block.
func ExtractSystemTextAndCacheControl(system any) (string, any) {
	switch v := system.(type) {
	case string:
		return strings.TrimSpace(v), nil
	case []any:
		var parts []string
		var cacheControl any
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			text, ok := m["text"].(string)
			if !ok || strings.TrimSpace(text) == "" {
				continue
			}
			parts = append(parts, text)
			// Several system blocks become one instruction message, so multiple markers
			// cannot keep their separate positions. Retain the last supplied nonnil marker
			// from included text with its TTL for that merged message.
			if cc, exists := m["cache_control"]; exists && cc != nil {
				cacheControl = cc
			}
		}
		return strings.Join(parts, "\n\n"), cacheControl
	default:
		return "", nil
	}
}

// RewriteSystemForNonClaudeCodeWithPromptBlocks replaces system with configured
// OAuth blocks and may prepend client instructions plus an assistant
// acknowledgment to messages. Raw system values are decoded first; blank
// instructions or joined text beginning with a recognized Claude banner skip
// migration.
//
// Invalid configured blocks retry with defaults, and failure before system
// replacement returns body. After replacement succeeds, later serialization or
// messages-update failure can return the replaced system without the injected
// pair. Original messages are copied as raw elements behind the pair, and the
// selected client cache marker travels with the instruction block.
func RewriteSystemForNonClaudeCodeWithPromptBlocks(body []byte, system any, expansionPrompt string, blocksConfig string) []byte {
	system = NormalizeSystemParam(system)
	expansionPrompt = DefaultClaudeOAuthExpansionPrompt(expansionPrompt)

	originalSystemText, originalSystemCacheControl := ExtractSystemTextAndCacheControl(system)

	// Try configured blocks before replacing system so malformed settings can
	// recover to the default billing, identity, and cached expansion layout while
	// the original request is still available if both builds fail.
	systemBlocks, blockErr := BuildClaudeOAuthSystemPromptBlocksJSON(body, expansionPrompt, blocksConfig)
	if blockErr != nil {
		logger.LegacyPrintf("service.gateway", "Warning: failed to build configured Claude OAuth system blocks: %v", blockErr)
		systemBlocks, blockErr = BuildClaudeOAuthSystemPromptBlocksJSON(body, expansionPrompt, "")
	}
	if blockErr != nil {
		logger.LegacyPrintf("service.gateway", "Warning: failed to build default Claude OAuth system blocks: %v", blockErr)
		return body
	}
	out, ok := SetJSONRawBytes(body, "system", BuildJSONArrayRaw(systemBlocks))
	if !ok {
		logger.LegacyPrintf("service.gateway", "Warning: failed to set Claude Code system prompt")
		return body
	}

	// Pair migrated client instructions with an acknowledgment before appending
	// raw history, keeping that instruction exchange ahead of every supplied turn
	// after OAuth blocks have replaced the system field.
	ccPromptTrimmed := strings.TrimSpace(ClaudeCodeSystemPrompt)
	if originalSystemText != "" && originalSystemText != ccPromptTrimmed && !HasClaudeCodePrefix(originalSystemText) {
		instructionBlock := map[string]any{
			"type": "text",
			"text": "[System Instructions]\n" + originalSystemText,
		}
		if originalSystemCacheControl != nil {
			instructionBlock["cache_control"] = originalSystemCacheControl
		}
		instrMsg, err1 := json.Marshal(map[string]any{
			"role": "user",
			"content": []map[string]any{
				instructionBlock,
			},
		})
		ackMsg, err2 := json.Marshal(map[string]any{
			"role": "assistant",
			"content": []map[string]any{
				{"type": "text", "text": "Understood. I will follow these instructions."},
			},
		})
		if err1 != nil || err2 != nil {
			logger.LegacyPrintf("service.gateway", "Warning: failed to marshal system-to-messages injection")
			return out
		}

		items := [][]byte{instrMsg, ackMsg}
		messagesResult := gjson.GetBytes(out, "messages")
		if messagesResult.IsArray() {
			messagesResult.ForEach(func(_, msg gjson.Result) bool {
				items = append(items, []byte(msg.Raw))
				return true
			})
		}

		// Original history follows the injected pair as raw elements to keep its
		// field layout. If this messages replacement fails, the earlier system
		// replacement remains in out.
		if next, setOk := SetJSONRawBytes(out, "messages", BuildJSONArrayRaw(items)); setOk {
			out = next
		}
	}

	return out
}

// CollectCacheControlPaths records array block cache paths for subsequent
// deletion. Thinking markers in system or message content are separated as
// invalid; top-level cache_control is outside this traversal, and tool markers
// form their own ordered list.
func CollectCacheControlPaths(body []byte) (invalidThinking []CacheControlPath, messagePaths []string, toolPaths []string, systemPaths []string) {
	if !mayContainCacheControlToken(body) {
		return nil, nil, nil, nil
	}
	root := parseAnthropicBodyView(body)
	system := root.Get("system")
	if system.IsArray() {
		sysIndex := 0
		system.ForEach(func(_, item gjson.Result) bool {
			if item.Get("cache_control").Exists() {
				path := fmt.Sprintf("system.%d.cache_control", sysIndex)
				if item.Get("type").String() == "thinking" {
					invalidThinking = append(invalidThinking, CacheControlPath{
						Path: path,
						Log:  "[Warning] Removed illegal cache_control from thinking block in system",
					})
				} else {
					systemPaths = append(systemPaths, path)
				}
			}
			sysIndex++
			return true
		})
	}

	messages := root.Get("messages")
	if messages.IsArray() {
		msgIndex := 0
		messages.ForEach(func(_, msg gjson.Result) bool {
			content := msg.Get("content")
			if content.IsArray() {
				contentIndex := 0
				content.ForEach(func(_, item gjson.Result) bool {
					if item.Get("cache_control").Exists() {
						path := fmt.Sprintf("messages.%d.content.%d.cache_control", msgIndex, contentIndex)
						if item.Get("type").String() == "thinking" {
							invalidThinking = append(invalidThinking, CacheControlPath{
								Path: path,
								Log:  fmt.Sprintf("[Warning] Removed illegal cache_control from thinking block in messages[%d].content[%d]", msgIndex, contentIndex),
							})
						} else {
							messagePaths = append(messagePaths, path)
						}
					}
					contentIndex++
					return true
				})
			}
			msgIndex++
			return true
		})
	}

	tools := root.Get("tools")
	if tools.IsArray() {
		toolIndex := 0
		tools.ForEach(func(_, tool gjson.Result) bool {
			if tool.Get("cache_control").Exists() {
				toolPaths = append(toolPaths, fmt.Sprintf("tools.%d.cache_control", toolIndex))
			}
			toolIndex++
			return true
		})
	}

	return invalidThinking, messagePaths, toolPaths, systemPaths
}

// EnforceCacheControlLimit makes outbound cache markers acceptable upstream.
// A byte precheck skips both walks when no \u escape can hide keys and at most
// four literal cache_control keys exist with neither thinking nor 1h markers;
// bodies with \u always take the full traversal path.
func EnforceCacheControlLimit(body []byte) []byte {
	if len(body) == 0 || bytes.Contains(body, jsonUnicodeEscapeBytes) {
		return raiseCacheControlTTLOrder(limitCacheControlBlocks(body))
	}
	if !bytes.Contains(body, cacheControlKeyBytes) {
		return body
	}
	if bytes.Count(body, cacheControlKeyBytes) <= MaxCacheControlBlocks && !bytes.Contains(body, thinkingBlockTypeBytes) {
		if !bytes.Contains(body, cacheTTL1hBytes) {
			return body
		}
		return raiseCacheControlTTLOrder(body)
	}
	return raiseCacheControlTTLOrder(limitCacheControlBlocks(body))
}

// collectCacheControlTargets groups block markers by location, separating
// markers on thinking blocks because upstream rejects them.
func collectCacheControlTargets(root gjson.Result) (invalidThinking, messageTargets, toolTargets, systemTargets []cacheControlTarget) {
	if system := root.Get("system"); system.IsArray() {
		system.ForEach(func(_, item gjson.Result) bool {
			if cc := item.Get("cache_control"); cc.Exists() {
				if item.Get("type").String() == "thinking" {
					invalidThinking = append(invalidThinking, cacheControlTarget{parent: item, cc: cc, log: "[Warning] Removed illegal cache_control from thinking block in system"})
				} else {
					systemTargets = append(systemTargets, cacheControlTarget{parent: item, cc: cc})
				}
			}
			return true
		})
	}
	if messages := root.Get("messages"); messages.IsArray() {
		msgIndex := 0
		messages.ForEach(func(_, msg gjson.Result) bool {
			if content := msg.Get("content"); content.IsArray() {
				contentIndex := 0
				content.ForEach(func(_, item gjson.Result) bool {
					if cc := item.Get("cache_control"); cc.Exists() {
						if item.Get("type").String() == "thinking" {
							invalidThinking = append(invalidThinking, cacheControlTarget{parent: item, cc: cc, log: fmt.Sprintf("[Warning] Removed illegal cache_control from thinking block in messages[%d].content[%d]", msgIndex, contentIndex)})
						} else {
							messageTargets = append(messageTargets, cacheControlTarget{parent: item, cc: cc})
						}
					}
					contentIndex++
					return true
				})
			}
			msgIndex++
			return true
		})
	}
	if tools := root.Get("tools"); tools.IsArray() {
		tools.ForEach(func(_, tool gjson.Result) bool {
			if cc := tool.Get("cache_control"); cc.Exists() {
				toolTargets = append(toolTargets, cacheControlTarget{parent: tool, cc: cc})
			}
			return true
		})
	}
	return invalidThinking, messageTargets, toolTargets, systemTargets
}

// deleteTargetCacheControl queues removal of one marker and reports whether an
// edit was added.
func deleteTargetCacheControl(target cacheControlTarget, edits *[]wirejson.SpanEdit) bool {
	if !target.parent.IsObject() {
		return false
	}
	cleaned, err := sjson.Delete(target.parent.Raw, "cache_control")
	if err != nil || cleaned == target.parent.Raw {
		return false
	}
	edit, ok := wirejson.NewSpanEdit(target.parent, cleaned)
	if !ok {
		return false
	}
	*edits = append(*edits, edit)
	return true
}

// raiseCacheControlTTLOrder sets ephemeral markers to 1h when a later marker
// uses 1h. Upstream reads tools, system, then messages, and rejects a 1h marker
// after a 5m one; an omitted ttl means 5m. Markers added by the OAuth
// preparation are 5m, so one client marker with 1h in messages would otherwise
// fail the request. Bodies whose order is already valid are returned unchanged.
func raiseCacheControlTTLOrder(body []byte) []byte {
	if len(body) == 0 || !bytes.Contains(body, []byte(CacheTTLTarget1h)) {
		return body
	}
	root := parseAnthropicBodyView(body)
	_, messageTargets, toolTargets, systemTargets := collectCacheControlTargets(root)
	type ttlTarget struct {
		parent gjson.Result
		cc     gjson.Result
	}
	targets := make([]ttlTarget, 0, len(toolTargets)+len(systemTargets)+len(messageTargets)+1)
	for _, group := range [][]cacheControlTarget{toolTargets, systemTargets, messageTargets} {
		for _, t := range group {
			targets = append(targets, ttlTarget{parent: t.parent, cc: t.cc})
		}
	}
	if topCC := root.Get("cache_control"); topCC.Exists() {
		targets = append(targets, ttlTarget{cc: topCC})
	}
	last := -1
	for i, t := range targets {
		if t.cc.Get("ttl").String() == CacheTTLTarget1h {
			last = i
		}
	}
	if last < 0 {
		return body
	}
	var edits []wirejson.SpanEdit
	for _, t := range targets[:last+1] {
		if t.cc.Get("type").String() != "ephemeral" || t.cc.Get("ttl").String() == CacheTTLTarget1h {
			continue
		}
		if next, err := sjson.Set(t.cc.Raw, "ttl", CacheTTLTarget1h); err == nil && next != t.cc.Raw {
			if edit, ok := wirejson.NewSpanEdit(t.cc, next); ok {
				edits = append(edits, edit)
			}
		}
	}
	if out, ok := wirejson.ApplySpanEdits(body, edits); ok {
		return out
	}
	return body
}

// limitCacheControlBlocks removes collected thinking markers and reduces other
// collected block markers toward MaxCacheControlBlocks. It counts message,
// tool, and system paths alongside any present top-level cache_control marker,
// because Anthropic counts automatic top-level caching as one of the four
// allowed breakpoint slots.
//
// Excess deletion prefers tools from the end, then messages from the start,
// then system blocks from the end. This order retains message anchors ahead of
// tool markers and delays system removal until needed. Failed deletions keep
// their fields and do not decrement excess, so the returned body can still
// exceed the intended limit when edits fail.
func limitCacheControlBlocks(body []byte) []byte {
	if len(body) == 0 || !mayContainCacheControlToken(body) {
		return body
	}
	root := parseAnthropicBodyView(body)
	invalidThinking, messageTargets, toolTargets, systemTargets := collectCacheControlTargets(root)
	var edits []wirejson.SpanEdit

	for _, item := range invalidThinking {
		if deleteTargetCacheControl(item, &edits) {
			logger.LegacyPrintf("service.gateway", "%s", item.log)
		}
	}

	count := len(messageTargets) + len(toolTargets) + len(systemTargets)
	if root.Get("cache_control").Exists() {
		count++
	}
	if count > MaxCacheControlBlocks {
		remaining := count - MaxCacheControlBlocks
		for i := len(toolTargets) - 1; i >= 0 && remaining > 0; i-- {
			if deleteTargetCacheControl(toolTargets[i], &edits) {
				remaining--
			}
		}
		for _, item := range messageTargets {
			if remaining <= 0 {
				break
			}
			if deleteTargetCacheControl(item, &edits) {
				remaining--
			}
		}
		for i := len(systemTargets) - 1; i >= 0 && remaining > 0; i-- {
			if deleteTargetCacheControl(systemTargets[i], &edits) {
				remaining--
			}
		}
	}
	if len(edits) == 0 {
		return body
	}
	if out, ok := wirejson.ApplySpanEdits(body, edits); ok {
		return out
	}
	return body
}

// InjectAnthropicCacheControlTTL1h changes existing ephemeral cache markers
// through ForceEphemeralCacheControlTTL. It includes top-level and block
// markers, leaves other cache types alone, and returns the body's accumulated
// successful edits.
func InjectAnthropicCacheControlTTL1h(body []byte) []byte {
	return ForceEphemeralCacheControlTTL(body, CacheTTLTarget1h)
}

// StripEphemeralCacheControlTTL removes explicit ttl fields from existing
// ephemeral cache_control markers at top level and in system, message, and
// tool arrays so every ephemeral marker uses Anthropic's universal five-minute
// default without emitting explicit ttl strings that older Bedrock models or
// compatible relays may reject. Non-ephemeral markers and markers without ttl
// remain untouched.
func StripEphemeralCacheControlTTL(body []byte) []byte {
	if len(body) == 0 || !mayContainCacheControlToken(body) {
		return body
	}
	root := parseAnthropicBodyView(body)
	var edits []wirejson.SpanEdit
	addCC := func(cc gjson.Result) {
		if !cc.IsObject() || cc.Get("type").String() != "ephemeral" || !cc.Get("ttl").Exists() {
			return
		}
		if next, err := sjson.Delete(cc.Raw, "ttl"); err == nil && next != cc.Raw {
			if edit, ok := wirejson.NewSpanEdit(cc, next); ok {
				edits = append(edits, edit)
			}
		}
	}
	addCC(root.Get("cache_control"))
	if system := root.Get("system"); system.IsArray() {
		system.ForEach(func(_, block gjson.Result) bool {
			addCC(block.Get("cache_control"))
			return true
		})
	}
	if messages := root.Get("messages"); messages.IsArray() {
		messages.ForEach(func(_, msg gjson.Result) bool {
			if content := msg.Get("content"); content.IsArray() {
				content.ForEach(func(_, block gjson.Result) bool {
					addCC(block.Get("cache_control"))
					return true
				})
			}
			return true
		})
	}
	if tools := root.Get("tools"); tools.IsArray() {
		tools.ForEach(func(_, tool gjson.Result) bool {
			addCC(tool.Get("cache_control"))
			return true
		})
	}
	if out, ok := wirejson.ApplySpanEdits(body, edits); ok {
		return out
	}
	return body
}

// ForceEphemeralCacheControlTTL sets ttl on existing ephemeral markers at top
// level and in system, message, or tool arrays. Empty body or ttl returns
// unchanged bytes; failed individual writes leave that marker's value in place.
func ForceEphemeralCacheControlTTL(body []byte, ttl string) []byte {
	if len(body) == 0 || ttl == "" || !mayContainCacheControlToken(body) {
		return body
	}
	root := parseAnthropicBodyView(body)
	var edits []wirejson.SpanEdit
	addCC := func(cc gjson.Result) {
		if !cc.IsObject() || cc.Get("type").String() != "ephemeral" || cc.Get("ttl").String() == ttl {
			return
		}
		if next, err := sjson.Set(cc.Raw, "ttl", ttl); err == nil && next != cc.Raw {
			if edit, ok := wirejson.NewSpanEdit(cc, next); ok {
				edits = append(edits, edit)
			}
		}
	}
	addCC(root.Get("cache_control"))
	if system := root.Get("system"); system.IsArray() {
		system.ForEach(func(_, block gjson.Result) bool {
			addCC(block.Get("cache_control"))
			return true
		})
	}
	if messages := root.Get("messages"); messages.IsArray() {
		messages.ForEach(func(_, msg gjson.Result) bool {
			if content := msg.Get("content"); content.IsArray() {
				content.ForEach(func(_, block gjson.Result) bool {
					addCC(block.Get("cache_control"))
					return true
				})
			}
			return true
		})
	}
	if tools := root.Get("tools"); tools.IsArray() {
		tools.ForEach(func(_, tool gjson.Result) bool {
			addCC(tool.Get("cache_control"))
			return true
		})
	}
	if out, ok := wirejson.ApplySpanEdits(body, edits); ok {
		return out
	}
	return body
}

// SystemHasClaudeCodeBillingAttribution reports a system-array text value with
// the billing prefix and an entrypoint marker. This identifies proxied traffic;
// callers use separate Claude Code-only validation for authorization.
func SystemHasClaudeCodeBillingAttribution(body []byte) bool {
	system := parseAnthropicBodyView(body).Get("system")
	if !system.IsArray() {
		return false
	}
	found := false
	system.ForEach(func(_, item gjson.Result) bool {
		text := item.Get("text").String()
		if strings.HasPrefix(text, wire.ClaudeCodeBillingHeaderPrefix+":") && strings.Contains(text, wire.ClaudeCodeEntrypointMarker) {
			found = true
			return false
		}
		return true
	})
	return found
}

// IsProxiedClaudeCodeRequest reports parsed metadata identity together with
// system billing attribution. Both checks need to succeed for the request to
// qualify, while authorization policy remains with the caller.
func IsProxiedClaudeCodeRequest(body []byte, metadataUserID string) bool {
	return wire.ParseMetadataUserID(metadataUserID) != nil && SystemHasClaudeCodeBillingAttribution(body)
}

// mayContainCacheControlToken screens raw JSON bytes for literal cache_control
// or Unicode escape sequences before traversing system, message, and tool arrays.
func mayContainCacheControlToken(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	return bytes.Contains(body, []byte("cache_control")) || wirejson.MayEscapePlainASCII(body)
}

// parseAnthropicBodyView borrows raw's backing bytes for read-only gjson lookups
// so top-level message and tool array probes do not heap-copy large payloads.
func parseAnthropicBodyView(raw []byte) gjson.Result {
	return wirejson.ParseView(raw)
}

// applyAnthropicSpanEdits replaces one borrowed node, returning body and false
// when its span no longer matches.
func applyAnthropicSpanEdits(body []byte, target gjson.Result, replacement string) ([]byte, bool) {
	edit, ok := wirejson.NewSpanEdit(target, replacement)
	if !ok {
		return body, false
	}
	out, ok := wirejson.ApplySpanEdits(body, []wirejson.SpanEdit{edit})
	if !ok {
		return body, false
	}
	return out, true
}
