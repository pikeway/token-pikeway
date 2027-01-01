package anthropic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// pikeway_cloak_billing_fields.go computes official billing turn fields.
// Rules come from the refused billing/diagnostics portions of CLIProxyAPI
// f7c738dad3, b4e7dbd2c9, 704d76b3bd, and 1fb379b7f7. Functions are pure and
// stateless: callers pass resolved continuity counters or explicit values, and
// string-form system billing blocks are preserved or normalized per source.

const (
	claudeCloakBillingPrefix         = "x-anthropic-billing-header"
	claudeCloakCurrentDateReminder   = "<system-reminder>\nAs you answer the user's questions, you can use the following context:\n# currentDate\nToday's date is "
	claudeCloakDefaultPromptIDPrefix = "cpa:prompt:"
)

var (
	claudeCloakPromptIDPattern  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	claudeCloakRequestIDPattern = regexp.MustCompile(`^req_[A-Za-z0-9_-]{1,36}$`)
	claudeCloakCCHDigitsRe      = regexp.MustCompile(`cch=[0-9a-f]{5};`)
)

// ClaudeCloakBillingInput supplies pure billing field inputs. PromptIndex is
// 0-based and TurnIndex is 1-based (values below range are clamped to 0 and 1).
// PromptID and PrevReqID override values already present in billing text; when
// PromptID is empty and needed, a deterministic UUIDv4 is derived from the
// body or PromptIDSeed. OmitTurnCounters suppresses cc_prompt_index/cc_turn_index.
type ClaudeCloakBillingInput struct {
	BaseURL             string
	Version             string
	Entrypoint          string
	Workload            string
	PrevReqID           string
	PromptID            string
	PromptIDSeed        string
	PromptIndex         int
	TurnIndex           int
	CCHSigning          bool
	IsSubagent          bool
	IncomingHeaders     http.Header
	OmitTurnCounters    bool
	EnsureBillingBlock  bool
	WriteTurnFields     bool
	CompletePassthrough bool
	RewriteVersion      bool
	RewriteEntrypoint   bool
	AllowSignedRewrite  bool
}

// ApplyClaudeCloakBillingFields applies selected official billing block field
// rules in place order and returns the updated JSON body. Steps:
//  1. EnsureBillingBlock prepends a generated billing text block when system[0]
//     is not already a billing block.
//  2. WriteTurnFields writes turn origin, prompt/turn counters, and (on the CCH
//     signing path) cc_prev_req and cc_prompt_id onto the billing block while
//     preserving unrelated billing tags.
//  3. CompletePassthrough fills only missing first-party passthrough turn tags
//     when BaseURL is first-party and CCHSigning is true, keeping caller tags.
//  4. RewriteVersion and RewriteEntrypoint apply the 1fb379b7f7 stabilized
//     identity alignment, skipping signed cch headers unless AllowSignedRewrite.
func ApplyClaudeCloakBillingFields(body []byte, input ClaudeCloakBillingInput) []byte {
	if len(body) == 0 {
		return body
	}
	entrypoint := strings.TrimSpace(input.Entrypoint)
	if entrypoint == "" {
		entrypoint = claudeCloakEntrypointCLI
	}
	isProbeOrHelper := claudeCloakIsProbeOrHelperBody(body)
	isSubagent := input.IsSubagent || claudeCloakIsSubagent(input.IncomingHeaders, body)
	firstParty := ClaudeCloakIsFirstPartyBaseURL(input.BaseURL)

	existingPrevReq, existingPromptID := ClaudeCloakExtractBillingTags(body)
	prevReq := existingPrevReq
	if input.PrevReqID != "" {
		prevReq = strings.TrimSpace(input.PrevReqID)
	}
	promptID := existingPromptID
	if input.PromptID != "" {
		promptID = strings.TrimSpace(input.PromptID)
	}
	if !isProbeOrHelper && promptID == "" {
		seed := input.PromptIDSeed
		if seed == "" {
			seed = claudeCloakDefaultPromptIDPrefix + claudeCloakBillingMessageText(body)
		}
		promptID = ClaudeCloakDeterministicPromptID(seed)
	}
	if isProbeOrHelper {
		prevReq = ""
		promptID = existingPromptID
		if input.PromptID != "" {
			promptID = strings.TrimSpace(input.PromptID)
		}
	}
	promptIndex, turnIndex := normalizedTurnCounters(input.PromptIndex, input.TurnIndex)

	updated := body
	_, _, hasBlock := claudeCloakBillingText(updated)
	if !hasBlock && input.EnsureBillingBlock {
		buildInput := input
		buildInput.PrevReqID = prevReq
		buildInput.PromptID = promptID
		buildInput.Entrypoint = entrypoint
		billingText := ClaudeCloakBuildBillingHeaderText(buildInput, updated)
		if blockJSON, err := wirejson.Marshal(struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{Type: "text", Text: billingText}); err == nil {
			updated = claudeCloakPrependSystemTextBlock(updated, blockJSON)
		}
	}

	if input.WriteTurnFields {
		if billingText, isStringSystem, ok := claudeCloakBillingText(updated); ok {
			text := billingText
			if input.CCHSigning && !isProbeOrHelper {
				text = claudeCloakSetBillingTag(text, "cc_prev_req", prevReq)
				text = claudeCloakSetBillingTag(text, "cc_prompt_id", promptID)
			}
			if !isSubagent && !isProbeOrHelper {
				text = claudeCloakSetBillingTag(text, "cc_turn_origin", ClaudeCloakTurnOriginForEntrypoint(entrypoint))
				if !input.OmitTurnCounters && promptID != "" {
					text = claudeCloakSetBillingTag(text, "cc_prompt_index", strconv.Itoa(promptIndex))
					text = claudeCloakSetBillingTag(text, "cc_turn_index", strconv.Itoa(turnIndex))
				}
			}
			updated = claudeCloakWriteBillingText(updated, text, isStringSystem, false)
		}
	}

	if input.CompletePassthrough && firstParty && input.CCHSigning && !isProbeOrHelper {
		if billingText, isStringSystem, ok := claudeCloakBillingText(updated); ok && strings.HasPrefix(billingText, claudeCloakBillingPrefix+":") {
			text := strings.TrimSpace(billingText)
			appendTag := func(key, value string) {
				if value == "" || ClaudeCloakExtractBillingTag(text, key) != "" {
					return
				}
				if !strings.HasSuffix(text, ";") {
					text += ";"
				}
				text += " " + key + "=" + value + ";"
			}
			appendTag("cc_prev_req", prevReq)
			appendTag("cc_prompt_id", promptID)
			if !isSubagent {
				billingEntrypoint := ClaudeCloakExtractBillingTag(text, "cc_entrypoint")
				if billingEntrypoint == "" {
					billingEntrypoint = entrypoint
				}
				appendTag("cc_turn_origin", ClaudeCloakTurnOriginForEntrypoint(billingEntrypoint))
				if !input.OmitTurnCounters && ClaudeCloakExtractBillingTag(text, "cc_prompt_id") != "" {
					appendTag("cc_prompt_index", strconv.Itoa(promptIndex))
					appendTag("cc_turn_index", strconv.Itoa(turnIndex))
				}
			}
			updated = claudeCloakWriteBillingText(updated, text, isStringSystem, true)
		}
	}

	if input.RewriteVersion || input.RewriteEntrypoint {
		if billingText, isStringSystem, ok := claudeCloakBillingText(updated); ok && strings.HasPrefix(billingText, claudeCloakBillingPrefix+":") {
			if input.AllowSignedRewrite || !claudeCloakCCHDigitsRe.MatchString(billingText) {
				text := billingText
				if input.RewriteVersion {
					if v := strings.TrimSpace(input.Version); v != "" {
						text, _ = claudeCloakRewriteBillingVersion(text, claudeCloakBillingMessageText(updated), v)
					}
				}
				if input.RewriteEntrypoint && entrypoint != "" {
					if start := strings.Index(text, "cc_entrypoint="); start >= 0 {
						valStart := start + len("cc_entrypoint=")
						valEnd := valStart
						for valEnd < len(text) && text[valEnd] != ';' && text[valEnd] != ' ' && text[valEnd] != '\t' {
							valEnd++
						}
						if strings.TrimSpace(text[valStart:valEnd]) != entrypoint {
							text = text[:valStart] + entrypoint + text[valEnd:]
							existingOrigin := ClaudeCloakExtractBillingTag(text, "cc_turn_origin")
							if existingOrigin != "" && ClaudeCloakTurnOriginForEntrypoint(entrypoint) != existingOrigin {
								text = claudeCloakRewriteBillingTag(text, "cc_turn_origin", ClaudeCloakTurnOriginForEntrypoint(entrypoint))
							}
						}
					}
				}
				updated = claudeCloakWriteBillingText(updated, text, isStringSystem, false)
			}
		}
	}
	return updated
}

// ClaudeCloakBuildBillingHeaderText builds an official billing header string
// matching generateBillingHeaderWithTurn from 704d76b3bd (and cc_turn_origin
// from f7c738dad3). cch is a placeholder here; signing happens later.
func ClaudeCloakBuildBillingHeaderText(input ClaudeCloakBillingInput, body []byte) string {
	entrypoint := strings.TrimSpace(input.Entrypoint)
	if entrypoint == "" {
		entrypoint = claudeCloakEntrypointCLI
	}
	version := strings.TrimSpace(input.Version)
	if version == "" {
		version = CLIVersion()
	}
	isSubagent := input.IsSubagent || claudeCloakIsSubagent(input.IncomingHeaders, body)
	isProbeOrHelper := claudeCloakIsProbeOrHelperBody(body)

	promptID := strings.TrimSpace(input.PromptID)
	if promptID == "" {
		_, promptID = ClaudeCloakExtractBillingTags(body)
	}
	prevReq := strings.TrimSpace(input.PrevReqID)
	if prevReq == "" {
		prevReq, _ = ClaudeCloakExtractBillingTags(body)
	}

	fingerprint := claudeCloakComputeFingerprintText(claudeCloakBillingMessageText(body), version)
	parts := []string{
		"x-anthropic-billing-header: cc_version=", version, ".", fingerprint,
		"; cc_entrypoint=", entrypoint, ";",
	}
	if input.CCHSigning {
		parts = append(parts, " cch=00000;")
	}
	if input.Workload != "" {
		parts = append(parts, " cc_workload=", input.Workload, ";")
	}
	if isSubagent {
		parts = append(parts, " cc_is_subagent=true;")
	}
	if input.CCHSigning {
		if prevReq != "" {
			parts = append(parts, " cc_prev_req=", prevReq, ";")
		}
		if promptID != "" {
			parts = append(parts, " cc_prompt_id=", promptID, ";")
		}
		if !isSubagent && !isProbeOrHelper {
			origin := ClaudeCloakTurnOriginForEntrypoint(entrypoint)
			if origin == "human" || origin == "sdk" {
				parts = append(parts, " cc_turn_origin=", origin, ";")
				if !input.OmitTurnCounters && ClaudeCloakIsFirstPartyBaseURL(input.BaseURL) && promptID != "" {
					promptIndex, turnIndex := normalizedTurnCounters(input.PromptIndex, input.TurnIndex)
					parts = append(parts, " cc_prompt_index=", strconv.Itoa(promptIndex), "; cc_turn_index=", strconv.Itoa(turnIndex), ";")
				}
			}
		}
	}
	return strings.Join(parts, "")
}

// ClaudeCloakTurnOriginForEntrypoint maps SDK entrypoints (sdk-cli, sdk-ts,
// sdk-py) to sdk and every other entrypoint to human.
func ClaudeCloakTurnOriginForEntrypoint(entrypoint string) string {
	switch strings.ToLower(strings.TrimSpace(entrypoint)) {
	case claudeCloakEntrypointSDKCLI, "sdk-ts", "sdk-py":
		return "sdk"
	default:
		return "human"
	}
}

// ClaudeCloakExtractBillingTag extracts key's value from an official billing
// string only at tag boundaries (start after prefix, colon, semicolon, space,
// or tab) and stops at the next semicolon.
func ClaudeCloakExtractBillingTag(billingText, key string) string {
	if !strings.HasPrefix(billingText, claudeCloakBillingPrefix+":") || key == "" {
		return ""
	}
	needle := key + "="
	searchFrom := len(claudeCloakBillingPrefix) + 1
	for searchFrom < len(billingText) {
		rel := strings.Index(billingText[searchFrom:], needle)
		if rel < 0 {
			return ""
		}
		candidate := searchFrom + rel
		prev := billingText[candidate-1]
		if prev == ':' || prev == ';' || prev == ' ' || prev == '\t' {
			val := billingText[candidate+len(needle):]
			if end := strings.IndexByte(val, ';'); end >= 0 {
				val = val[:end]
			}
			return strings.TrimSpace(val)
		}
		searchFrom = candidate + len(needle)
	}
	return ""
}

// ClaudeCloakExtractBillingTags extracts validated cc_prev_req (req_*) and
// lowercased RFC 4122 UUIDv4 cc_prompt_id from the leading billing block or a
// string system billing marker.
func ClaudeCloakExtractBillingTags(body []byte) (prevReq, promptID string) {
	billingText := claudeCloakLeadingBillingRaw(body)
	if billingText == "" || !strings.HasPrefix(billingText, claudeCloakBillingPrefix+":") {
		return "", ""
	}
	prev := ClaudeCloakExtractBillingTag(billingText, "cc_prev_req")
	if claudeCloakRequestIDPattern.MatchString(prev) {
		prevReq = prev
	}
	pid := ClaudeCloakExtractBillingTag(billingText, "cc_prompt_id")
	if ClaudeCloakIsValidPromptID(pid) {
		promptID = strings.ToLower(pid)
	}
	return prevReq, promptID
}

// ClaudeCloakIsValidPromptID checks strict RFC 4122 UUIDv4 semantics matching
// Claude Code's prompt ID format.
func ClaudeCloakIsValidPromptID(id string) bool {
	id = strings.TrimSpace(id)
	if !claudeCloakPromptIDPattern.MatchString(id) {
		return false
	}
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.Version() == 4 && parsed.Variant() == uuid.RFC4122
}

// ClaudeCloakDeterministicPromptID generates a deterministic RFC 4122 UUIDv4
// from the SHA-256 digest of seed.
func ClaudeCloakDeterministicPromptID(seed string) string {
	digest := sha256.Sum256([]byte(seed))
	digest[6] = (digest[6] & 0x0f) | 0x40
	digest[8] = (digest[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		digest[0:4],
		digest[4:6],
		digest[6:8],
		digest[8:10],
		digest[10:16],
	)
}

// ClaudeCloakIsNewPromptTurn reports whether the last message starts a new user
// prompt (versus a tool_result continuation) and false for probes/helpers.
func ClaudeCloakIsNewPromptTurn(body []byte) bool {
	if claudeCloakIsProbeOrHelperBody(body) {
		return false
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return true
	}
	arr := messages.Array()
	if len(arr) == 0 {
		return true
	}
	lastMsg := arr[len(arr)-1]
	if lastMsg.Get("role").String() != "user" {
		return false
	}
	content := lastMsg.Get("content")
	if content.IsArray() {
		for _, part := range content.Array() {
			if part.Get("type").String() == "tool_result" {
				return false
			}
		}
	}
	return true
}

// ClaudeCloakNextTurnCounters advances the 0-based cc_prompt_index and 1-based
// cc_turn_index from a prior committed prompt/turn state. When hasPriorPrompt
// is false both reset to (0, 1); a new prompt increments promptIndex and resets
// turnIndex to 1; a continuation keeps promptIndex and advances turnIndex to at
// least 2.
func ClaudeCloakNextTurnCounters(prevPromptIndex, prevTurnIndex int, isNewPromptTurn, hasPriorPrompt bool) (promptIndex, turnIndex int) {
	if !hasPriorPrompt {
		return 0, 1
	}
	if prevPromptIndex < 0 {
		prevPromptIndex = 0
	}
	if !isNewPromptTurn {
		return prevPromptIndex, max(prevTurnIndex+1, 2)
	}
	return prevPromptIndex + 1, 1
}

// ClaudeCloakEnsureModelFallbacks fills missing body.fallbacks for cloaked
// Opus 5.5 (claude-opus-4-8) and Fable 5.1 (claude-opus-5) models per f7c738dad3.
// Caller-supplied fallbacks are never overwritten and probes/helpers skip
// injection. Run before beta computation so fallback betas follow body state.
func ClaudeCloakEnsureModelFallbacks(body []byte, modelID string) []byte {
	if len(body) == 0 || claudeCloakIsProbeOrHelperBody(body) || gjson.GetBytes(body, "fallbacks").Exists() {
		return body
	}
	model := strings.TrimSpace(modelID)
	if model == "" {
		model = gjson.GetBytes(body, "model").String()
	}
	fallback := ""
	if claudeCloakIsOpus55Model(model) {
		fallback = "claude-opus-4-8"
	} else if claudeCloakIsFable51Model(model) {
		fallback = "claude-opus-5"
	}
	if fallback == "" {
		return body
	}
	updated, err := sjson.SetRawBytes(body, "fallbacks", []byte(`[{"model":"`+fallback+`"}]`))
	if err != nil {
		return body
	}
	return updated
}

// ClaudeCloakSetDiagnostics writes body.diagnostics.previous_message_id to the
// supplied upstream message ID or null when empty, matching the diagnostics
// body field paired with cache-diagnosis-2026-04-07.
func ClaudeCloakSetDiagnostics(body []byte, previousMessageID string) []byte {
	if len(body) == 0 {
		return body
	}
	value := struct {
		PreviousMessageID *string `json:"previous_message_id"`
	}{}
	if previousMessageID != "" {
		value.PreviousMessageID = &previousMessageID
	}
	raw, err := wirejson.Marshal(value)
	if err != nil {
		return body
	}
	updated, err := sjson.SetRawBytes(body, "diagnostics", raw)
	if err != nil {
		return body
	}
	return updated
}

func normalizedTurnCounters(promptIndex, turnIndex int) (int, int) {
	if promptIndex < 0 {
		promptIndex = 0
	}
	if turnIndex < 1 {
		turnIndex = 1
	}
	return promptIndex, turnIndex
}

func claudeCloakBillingText(body []byte) (text string, isStringSystem bool, ok bool) {
	system := gjson.GetBytes(body, "system")
	if system.IsArray() {
		arr := system.Array()
		if len(arr) == 0 {
			return "", false, false
		}
		t := arr[0].Get("text")
		if !t.Exists() || t.Type != gjson.String || !strings.HasPrefix(t.String(), claudeCloakBillingPrefix) {
			return "", false, false
		}
		return t.String(), false, true
	}
	if system.Type == gjson.String && strings.HasPrefix(system.String(), claudeCloakBillingPrefix) {
		return system.String(), true, true
	}
	return "", false, false
}

func claudeCloakLeadingBillingRaw(body []byte) string {
	system := gjson.GetBytes(body, "system")
	if system.IsArray() {
		arr := system.Array()
		if len(arr) > 0 {
			return arr[0].Get("text").String()
		}
		return ""
	}
	if system.Type == gjson.String {
		return system.String()
	}
	return ""
}

func claudeCloakWriteBillingText(body []byte, text string, isStringSystem, convertStringToArray bool) []byte {
	if isStringSystem {
		if !convertStringToArray {
			updated, err := sjson.SetBytes(body, "system", text)
			if err != nil {
				return body
			}
			return updated
		}
		block, err := wirejson.Marshal(struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{Type: "text", Text: text})
		if err != nil {
			return body
		}
		arr := append(append([]byte{'['}, block...), ']')
		updated, err := sjson.SetRawBytes(body, "system", arr)
		if err != nil {
			return body
		}
		return updated
	}
	updated, err := sjson.SetBytes(body, "system.0.text", text)
	if err != nil {
		return body
	}
	return updated
}

func claudeCloakPrependSystemTextBlock(body []byte, blockJSON []byte) []byte {
	sys := gjson.GetBytes(body, "system")
	var next string
	switch {
	case sys.IsArray():
		inner := strings.TrimSpace(sys.Raw)
		if inner == "[]" {
			next = "[" + string(blockJSON) + "]"
		} else {
			next = "[" + string(blockJSON) + "," + inner[1:]
		}
	case sys.Type == gjson.String:
		orig, err := wirejson.Marshal(struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{Type: "text", Text: sys.String()})
		if err != nil {
			return body
		}
		next = "[" + string(blockJSON) + "," + string(orig) + "]"
	default:
		next = "[" + string(blockJSON) + "]"
	}
	updated, err := sjson.SetRawBytes(body, "system", []byte(next))
	if err != nil {
		return body
	}
	return updated
}

func claudeCloakSetBillingTag(billingText, key, value string) string {
	if value == "" {
		return billingText
	}
	if ClaudeCloakExtractBillingTag(billingText, key) != "" {
		return claudeCloakRewriteBillingTag(billingText, key, value)
	}
	text := strings.TrimSpace(billingText)
	if !strings.HasSuffix(text, ";") {
		text += ";"
	}
	return text + " " + key + "=" + value + ";"
}

func claudeCloakRewriteBillingTag(billingText, key, value string) string {
	needle := key + "="
	start := strings.Index(billingText, needle)
	if start < 0 {
		return billingText
	}
	start += len(needle)
	end := strings.IndexByte(billingText[start:], ';')
	if end < 0 {
		end = len(billingText) - start
	}
	return billingText[:start] + value + billingText[start+end:]
}

func claudeCloakRewriteBillingVersion(billingText, messageText, targetVersion string) (string, bool) {
	targetVersion = strings.TrimSpace(targetVersion)
	if targetVersion == "" || !strings.HasPrefix(billingText, claudeCloakBillingPrefix+":") {
		return billingText, false
	}
	const key = "cc_version="
	searchFrom := len(claudeCloakBillingPrefix) + 1
	keyIdx := -1
	for searchFrom < len(billingText) {
		rel := strings.Index(billingText[searchFrom:], key)
		if rel < 0 {
			break
		}
		candidate := searchFrom + rel
		prev := billingText[candidate-1]
		if prev == ':' || prev == ';' || prev == ' ' || prev == '\t' {
			keyIdx = candidate
			break
		}
		searchFrom = candidate + len(key)
	}
	if keyIdx < 0 {
		return billingText, false
	}
	valStart := keyIdx + len(key)
	valEnd := valStart
	for valEnd < len(billingText) {
		ch := billingText[valEnd]
		if ch == ';' || ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			break
		}
		valEnd++
	}
	rawVal := billingText[valStart:valEnd]
	dot := strings.LastIndexByte(rawVal, '.')
	if dot <= 0 || len(rawVal)-dot-1 != 3 {
		return billingText, false
	}
	clientVersion := rawVal[:dot]
	clientFP := rawVal[dot+1:]
	if !claudeCloakSemverPattern.MatchString(clientVersion) || !claudeCloakIsLowerHex3(clientFP) {
		return billingText, false
	}
	if clientVersion == targetVersion {
		return billingText, false
	}
	if claudeCloakComputeFingerprintText(messageText, clientVersion) != clientFP {
		return billingText, false
	}
	targetFP := claudeCloakComputeFingerprintText(messageText, targetVersion)
	return billingText[:valStart] + targetVersion + "." + targetFP + billingText[valEnd:], true
}

func claudeCloakIsLowerHex3(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func claudeCloakBillingMessageText(payload []byte) string {
	messages := gjson.GetBytes(payload, "messages")
	if !messages.IsArray() {
		return ""
	}
	var content gjson.Result
	messages.ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("role").String() != "user" {
			return true
		}
		content = msg.Get("content")
		return false
	})
	if !content.Exists() {
		return ""
	}
	if content.Type == gjson.String {
		return content.String()
	}
	if content.IsArray() {
		found := ""
		content.ForEach(func(_, part gjson.Result) bool {
			if part.Get("type").String() != "text" {
				return true
			}
			text := part.Get("text").String()
			isContextReminder := strings.HasPrefix(text, "<system-reminder>") && strings.Contains(text, "</system-reminder>")
			if !strings.HasPrefix(text, claudeCloakCurrentDateReminder) && !isContextReminder {
				found = text
				return false
			}
			return true
		})
		return found
	}
	return ""
}

func claudeCloakComputeFingerprintText(messageText, version string) string {
	units := utf16.Encode([]rune(messageText))
	var sampled [3]uint16
	for i, idx := range [...]int{4, 7, 20} {
		sampled[i] = '0'
		if idx < len(units) {
			sampled[i] = units[idx]
		}
	}
	input := FingerprintSalt + string(utf16.Decode(sampled[:])) + version
	h := sha256.Sum256([]byte(input))
	return hex.EncodeToString(h[:])[:3]
}
