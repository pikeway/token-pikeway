package antigravity

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	googlewire "github.com/TokenFlux/TokenRouter/internal/protocol/google"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// payload.go prepares Antigravity request envelopes, identity instructions,
// and Gemini tool and response schemas.
// Antigravity generation payloads carry a project and internal model route
// outside the Gemini request object. The envelope carries the model supplied by
// the caller alongside a new agent request ID and a fixed client identity.
//
// InjectIdentityPatchToGeminiRequestWithPrompt prepends custom or default
// identity instructions through lossless jsontext member rewriting, whereas
// InjectIdentityPatchToGeminiRequest and CleanGeminiRequest decode mutable JSON
// maps and reencode when their conditions require changes. Both identity patch
// entry points first neutralize leading Claude billing attribution lines and
// stale client identity openers in every systemInstruction text part so a stale
// marker later in the part list is never skipped by an earlier identity hit.
// Existing camelCase declaration arrays take precedence. Directly supplied
// schema maps can be mutated by schema cleaners; byte wrappers work on
// separately decoded objects.

const (
	// MaxTokensBudgetPadding defines the additional output allowance above
	// thinking budgets for callers enforcing the Claude max-token relationship.
	MaxTokensBudgetPadding = 1000

	// antigravityIdentity supplies the built-in platform instruction when
	// identity patching is enabled and no user identity marker is present.
	antigravityIdentity = `<identity>
You are Antigravity, a powerful agentic AI coding assistant designed by the Google Deepmind team working on Advanced Agentic Coding.
You are pair programming with a USER to solve their coding task. The task may require creating a new codebase, modifying or debugging an existing codebase, or simply answering a question.
The USER will send you requests, which you must always prioritize addressing. Along with each USER request, we will attach additional metadata about their current state, such as what files they have open and where their cursor is.
This information may or may not be relevant to the coding task, it is up for you to decide.
</identity>
<communication_style>
- **Proactiveness**. As an agent, you are allowed to be proactive, but only in the course of completing the user's task. For example, if the user asks you to add a new component, you can edit the code, verify build and test statuses, and take any other obvious follow-up actions, such as performing additional research. However, avoid surprising the user. For example, if the user asks HOW to approach something, you should answer their question and instead of jumping into editing a file.</communication_style>`
)

var (
	// AntigravityPassthroughErrorMessages lists lowercase fragments that permit upstream
	// text to reach clients through substring matching in local error handling.
	AntigravityPassthroughErrorMessages = []string{
		"prompt is too long",
	}

	// ErrProjectIDRequired reports a missing trimmed project for the generic
	// v1internal wrapper, before generation data can be serialized for sending.
	ErrProjectIDRequired = errors.New("this standard-tier Antigravity provider requires project_id")

	// DefaultAntigravityModelMapping is an allocated empty map so the admin
	// defaults endpoint encodes it as a JSON object.
	DefaultAntigravityModelMapping = map[string]string{}

	// systemIdentityOpeners matches vendor identity declarations anchored at
	// the start of a system block so user instructions that merely mention
	// Claude, GPT, or their vendors remain untouched.
	systemIdentityOpeners = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^[ \t\r\n]*You are a Claude agent, built on Anthropic'?s Claude Agent SDK\.?`),
		regexp.MustCompile(`(?i)^[ \t\r\n]*You are Claude Code, Anthropic'?s official CLI for Claude\.?`),
		regexp.MustCompile(`(?i)^[ \t\r\n]*You are Codex,? (?:a coding agent |an agent )?based on GPT-[0-9]+(?:\.[0-9]+)*(?:-[a-z0-9]+)*\.?`),
		regexp.MustCompile(`(?i)^[ \t\r\n]*You are Codex, a coding agent\.`),
		regexp.MustCompile(`(?i)^[ \t\r\n]*You are GPT-[0-9]+(?:\.[0-9]+)*(?:-[a-z0-9]+)* running in the Codex CLI\.?`),
	}
)

// GetDefaultIdentityPatch returns the built-in Antigravity identity
// instruction for request preparation.
func GetDefaultIdentityPatch() string {
	return antigravityIdentity
}

// ApplyThinkingModelSuffix selects the Sonnet 4.5 thinking name when enabled
// and the mapped name exactly matches its base. Other names and disabled
// thinking retain their supplied model identity.
func ApplyThinkingModelSuffix(mappedModel string, thinkingEnabled bool) string {
	if !thinkingEnabled {
		return mappedModel
	}
	if mappedModel == "claude-sonnet-4-5" {
		return "claude-sonnet-4-5-thinking"
	}
	return mappedModel
}

// InjectIdentityPatchToGeminiRequest neutralizes stale system identities and
// attribution lines in every camelCase systemInstruction text part, then adds
// the default identity before existing parts when none carries the Antigravity
// marker. Callers supply a nonnull JSON object; decoded numeric values use
// float64 when a changed request is reencoded.
//
// Every part is inspected before deciding whether to inject so an early
// "You are Antigravity" marker never hides stale identities in later parts.
// When a marker is already present, the supplied bytes return unchanged only if
// no part needed neutralization. Otherwise existing parts follow the injected
// part, while absent or differently shaped instruction/parts values are
// replaced. This ordering keeps user instructions after the platform identity
// without appending another identity to a marked request.
func InjectIdentityPatchToGeminiRequest(body []byte) ([]byte, error) {
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, fmt.Errorf("parse Gemini request: %w", err)
	}

	identityFound := false
	systemChanged := false
	if sysInst, ok := request["systemInstruction"].(map[string]any); ok {
		if parts, ok := sysInst["parts"].([]any); ok {
			for _, part := range parts {
				partMap, ok := part.(map[string]any)
				if !ok {
					continue
				}
				text, ok := partMap["text"].(string)
				if !ok {
					continue
				}
				neutral := neutralizeSystemIdentity(text)
				if neutral != text {
					partMap["text"] = neutral
					systemChanged = true
				}
				if strings.Contains(neutral, "You are Antigravity") {
					identityFound = true
				}
			}
		}
	}
	if identityFound {
		if systemChanged {
			return json.Marshal(request)
		}
		return body, nil
	}

	identityPatch := GetDefaultIdentityPatch()

	// Prepend the identity to existing parts so user instructions remain present;
	// a supplied marker selects unchanged bytes before any reserialization
	// occurs.
	newPart := map[string]any{"text": identityPatch}

	if existing, ok := request["systemInstruction"].(map[string]any); ok {
		if parts, ok := existing["parts"].([]any); ok {
			existing["parts"] = append([]any{newPart}, parts...)
		} else {
			existing["parts"] = []any{newPart}
		}
	} else {
		request["systemInstruction"] = map[string]any{
			"parts": []any{newPart},
		}
	}

	return json.Marshal(request)
}

// InjectIdentityPatchToGeminiRequestWithPrompt neutralizes leading attribution
// lines and stale identity openers in every camelCase systemInstruction text
// part, then prepends customPrompt (or GetDefaultIdentityPatch when customPrompt
// trims to empty) before existing parts via lossless jsontext member rewriting.
// Parts that carry a marker after neutralization suppress injection without
// skipping later parts; other part members, member order, and 64-bit integers
// outside systemInstruction remain intact. Non-object inputs or malformed JSON
// return a parse error.
// @project-doc docs/interfaces/antigravity_upstream.md#antigravity_system_identity
func InjectIdentityPatchToGeminiRequestWithPrompt(body []byte, customPrompt string) ([]byte, error) {
	// textPartPayload encodes a single Gemini text part inside systemInstruction.parts.
	type textPartPayload struct {
		Text string `json:"text"` // injected identity instruction text
	}

	topMembers, err := wirejson.ParseOrderedObject(body)
	if err != nil {
		return nil, fmt.Errorf("parse Gemini request: invalid JSON object")
	}

	identityFound := false
	systemChanged := false
	var existingParts []jsontext.Value
	sysIdx := topMembers.IndexLast("systemInstruction")
	var sysMembers wirejson.OrderedObject
	hasSysObject := false
	partsIdx := -1
	if sysIdx >= 0 {
		if parsedSys, sysErr := wirejson.ParseOrderedObject(topMembers[sysIdx].Value); sysErr == nil {
			hasSysObject = true
			sysMembers = parsedSys
			partsIdx = sysMembers.IndexLast("parts")
			if partsIdx >= 0 {
				if elems, arrErr := wirejson.ParseRawArray(sysMembers[partsIdx].Value); arrErr == nil {
					existingParts = make([]jsontext.Value, len(elems))
					for i, elem := range elems {
						updated, changed, foundMarker, partErr := neutralizeGeminiSystemPart(elem)
						if partErr != nil {
							return nil, partErr
						}
						existingParts[i] = updated
						systemChanged = systemChanged || changed
						identityFound = identityFound || foundMarker
					}
				}
			}
		}
	}

	if identityFound {
		if !systemChanged {
			return body, nil
		}
		return encodeGeminiSystemInstructionParts(topMembers, sysMembers, sysIdx, partsIdx, hasSysObject, existingParts)
	}

	identityPatch := strings.TrimSpace(customPrompt)
	if identityPatch == "" {
		identityPatch = GetDefaultIdentityPatch()
	}
	newPartBytes, err := jsonv2.Marshal(textPartPayload{Text: identityPatch}, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil, fmt.Errorf("marshal identity patch part: %w", err)
	}

	allParts := make([]jsontext.Value, 0, 1+len(existingParts))
	allParts = append(allParts, jsontext.Value(newPartBytes))
	allParts = append(allParts, existingParts...)
	return encodeGeminiSystemInstructionParts(topMembers, sysMembers, sysIdx, partsIdx, hasSysObject, allParts)
}

// neutralizeGeminiSystemPart applies neutralizeSystemIdentity to the last text
// member of one systemInstruction part object and reports whether text changed
// and whether the resulting text contains the Antigravity identity marker.
// Non-object parts, missing text, and non-string text return unchanged without
// rewriting so other part members and encoding stay byte-identical.
func neutralizeGeminiSystemPart(raw jsontext.Value) (jsontext.Value, bool, bool, error) {
	partMembers, err := wirejson.ParseOrderedObject(raw)
	if err != nil {
		return raw, false, false, nil
	}
	textIdx := partMembers.IndexLast("text")
	if textIdx < 0 {
		return raw, false, false, nil
	}
	var txt string
	if err := jsonv2.Unmarshal(partMembers[textIdx].Value, &txt, jsontext.AllowInvalidUTF8(true)); err != nil {
		return raw, false, false, nil
	}
	neutral := neutralizeSystemIdentity(txt)
	foundMarker := strings.Contains(neutral, "You are Antigravity")
	if neutral == txt {
		return raw, false, foundMarker, nil
	}
	encodedText, err := jsonv2.Marshal(neutral, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return raw, false, false, err
	}
	partMembers[textIdx].Value = jsontext.Value(encodedText)
	updated, err := partMembers.Encode()
	if err != nil {
		return raw, false, false, err
	}
	return updated, true, foundMarker, nil
}

// encodeGeminiSystemInstructionParts writes parts into the last systemInstruction
// (and last parts member when present) of an already parsed top-level request.
func encodeGeminiSystemInstructionParts(
	topMembers, sysMembers wirejson.OrderedObject,
	sysIdx, partsIdx int,
	hasSysObject bool,
	parts []jsontext.Value,
) ([]byte, error) {
	newPartsValue, err := wirejson.EncodeRawArray(parts)
	if err != nil {
		return nil, err
	}
	if hasSysObject {
		if partsIdx >= 0 {
			sysMembers[partsIdx].Value = newPartsValue
		} else {
			sysMembers = append(sysMembers, wirejson.Member{Name: "parts", Value: newPartsValue})
		}
	} else {
		sysMembers = wirejson.OrderedObject{{Name: "parts", Value: newPartsValue}}
	}
	sysBytes, err := sysMembers.Encode()
	if err != nil {
		return nil, err
	}
	if sysIdx >= 0 {
		topMembers[sysIdx].Value = sysBytes
	} else {
		topMembers = append(topMembers, wirejson.Member{Name: "systemInstruction", Value: sysBytes})
	}
	return topMembers.Encode()
}

// neutralizeSystemIdentity removes a leading Claude attribution metadata line
// and rewrites a leading client identity sentence into a neutral identity while
// keeping the rest of the block. This is prompt text, not an HTTP header, and is
// scoped to Antigravity forwarding because native Anthropic OAuth can require
// the attribution header in system prompts.
func neutralizeSystemIdentity(text string) string {
	text = stripClaudeAttribution(text)
	for _, re := range systemIdentityOpeners {
		if loc := re.FindStringIndex(text); loc != nil {
			if strings.HasPrefix(text[loc[1]:], ",") {
				return "You are an AI agent" + text[loc[1]:]
			}
			if loc[1] < len(text) && !strings.ContainsAny(text[loc[1]:loc[1]+1], " \t\r\n") {
				continue
			}
			return "You are an AI agent." + text[loc[1]:]
		}
	}
	return text
}

// stripClaudeAttribution removes one leading x-anthropic-billing-header line
// after optional leading whitespace and returns the remaining text after LF,
// CRLF, or CR unchanged. Text without a leading colon-terminated billing header
// line is returned verbatim.
func stripClaudeAttribution(text string) string {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if !strings.HasPrefix(trimmed, "x-anthropic-billing-header:") {
		return text
	}
	end := strings.IndexAny(trimmed, "\r\n")
	if end < 0 {
		return ""
	}
	rest := trimmed[end+1:]
	if trimmed[end] == '\r' {
		rest = strings.TrimPrefix(rest, "\n")
	}
	return rest
}

// WrapV1InternalRequest adds project/model routing and a fresh agent ID around
// decoded request data. projectID is trimmed and required; request JSON can be
// any decoded value, and reencoding uses ordinary float64 numbers.
func WrapV1InternalRequest(projectID, model string, originalBody []byte) ([]byte, error) {
	var request any
	if err := json.Unmarshal(originalBody, &request); err != nil {
		return nil, fmt.Errorf("parse request body: %w", err)
	}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, ErrProjectIDRequired
	}

	wrapped := map[string]any{
		"project":     projectID,
		"requestId":   "agent-" + uuid.New().String(),
		"userAgent":   "antigravity", // fixed protocol identity
		"requestType": "agent",
		"model":       model,
		"request":     request,
	}

	return json.Marshal(wrapped)
}

// PrepareConvertedRequest completes a request converted from another client
// protocol. It injects the identity prompt, normalizes schemas, and returns the
// Gemini body with its v1internal envelope. A blank identityPrompt selects the
// built-in prompt, and failed schema cleanup keeps the codec's own schemas.
//
// v1internal answers 400 when toolConfig is absent, even for requests without
// tools, so a request that expresses no tool choice carries the official
// client's VALIDATED mode.
func PrepareConvertedRequest(projectID, model, identityPrompt string, body []byte) ([]byte, []byte, error) {
	body, err := InjectIdentityPatchToGeminiRequestWithPrompt(body, identityPrompt)
	if err != nil {
		return nil, nil, fmt.Errorf("inject antigravity identity patch: %w", err)
	}
	if cleaned, cleanErr := CleanGeminiRequest(body); cleanErr == nil {
		body = cleaned
	}
	if !gjson.GetBytes(body, "toolConfig").Exists() {
		body, err = sjson.SetBytes(body, "toolConfig.functionCallingConfig.mode", "VALIDATED")
		if err != nil {
			return nil, nil, fmt.Errorf("set antigravity tool config: %w", err)
		}
	}
	wrapped, err := WrapV1InternalRequest(projectID, model, body)
	if err != nil {
		return nil, nil, err
	}
	return body, wrapped, nil
}

// IsSignatureRelatedError searches extracted platform text or the raw body for
// signature and expected-thinking wording. Matching is case-insensitive and
// broad; callers use HTTP status and policy to decide whether it permits
// recovery.
func IsSignatureRelatedError(respBody []byte) bool {
	msg := strings.ToLower(strings.TrimSpace(googlewire.ExtractPlatformMessage(respBody)))
	if msg == "" {
		// Search captured body text when structured extraction is blank so
		// compatible or malformed envelopes can still supply a signature recovery
		// marker.
		msg = strings.ToLower(string(respBody))
	}

	// Accept both signature and thought_signature wording.
	if strings.Contains(msg, "thought_signature") || strings.Contains(msg, "signature") {
		return true
	}

	// Expected-thinking wording also selects the signature-related category here;
	// the response owner still checks status and policy before attempting recovery.
	if strings.Contains(msg, "expected") && (strings.Contains(msg, "thinking") || strings.Contains(msg, "redacted_thinking")) {
		return true
	}

	return false
}

// IsPromptTooLongError recognizes prompt/context length or max_tokens wording
// in platform text. Blank extraction searches the raw body; callers determine
// status and model-fallback eligibility separately from this textual
// classifier.
func IsPromptTooLongError(respBody []byte) bool {
	msg := strings.ToLower(strings.TrimSpace(googlewire.ExtractPlatformMessage(respBody)))
	if msg == "" {
		// Search the captured body when structured extraction is blank so an
		// unrecognized envelope can still provide a prompt-length recovery marker.
		msg = strings.ToLower(string(respBody))
	}
	return strings.Contains(msg, "prompt is too long") ||
		strings.Contains(msg, "request is too long") ||
		strings.Contains(msg, "context length exceeded") ||
		strings.Contains(msg, "max_tokens")
}

// IsPassthroughErrorMessage reports whether case-folded text contains a
// locally allowed message pattern.
func IsPassthroughErrorMessage(msg string) bool {
	lower := strings.ToLower(msg)
	for _, pattern := range AntigravityPassthroughErrorMessages {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

// GetPassthroughOrDefault returns upstream text when its case-folded spelling
// contains an allowed pattern. Otherwise it returns defaultMsg, letting caller
// error handling retain fixed client-facing text for other failures.
func GetPassthroughOrDefault(upstreamMsg, defaultMsg string) string {
	if IsPassthroughErrorMessage(upstreamMsg) {
		return upstreamMsg
	}
	return defaultMsg
}

// CleanGeminiRequest cleans decoded object schemas under Gemini function
// declarations and structured-output generation config for Antigravity's
// v1internal schema contract. Invalid JSON returns an error; a request without
// any selected object schema map returns its supplied bytes unchanged.
//
// An existing camelCase functionDeclarations array takes precedence over
// function_declarations even when empty. Within each declaration, parameters
// takes precedence over parametersJsonSchema and parameters_json_schema, and
// any cleaned schema writes into parameters while removing the JSON Schema
// aliases so mutually exclusive fields never coexist. Under generationConfig
// (or generation_config), responseSchema takes precedence over response_schema,
// responseJsonSchema, and response_json_schema and writes the cleaned map into
// responseSchema while removing alternate keys.
func CleanGeminiRequest(body []byte) ([]byte, error) {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if err := pikewayValidateRequestSchemas(payload); err != nil {
		return nil, err
	} // Pikeway: reject conflicting literals.

	modified := false

	if tools, ok := payload["tools"].([]any); ok && len(tools) > 0 {
		for _, t := range tools {
			toolMap, ok := t.(map[string]any)
			if !ok {
				continue
			}

			// Prefer an existing camelCase declaration array over snake_case so cleanup
			// uses one selected schema source; unchanged tools bypass request
			// reserialization.
			var funcs []any
			if f, ok := toolMap["functionDeclarations"].([]any); ok {
				funcs = f
			} else if f, ok := toolMap["function_declarations"].([]any); ok {
				funcs = f
			}

			if len(funcs) == 0 {
				continue
			}

			for _, f := range funcs {
				funcMap, ok := f.(map[string]any)
				if !ok {
					continue
				}

				if cleanAntigravitySchemaField(funcMap, "parameters", "parameters", "parametersJsonSchema", "parameters_json_schema") {
					modified = true
				}
			}
		}
	}

	// Prefer camelCase generationConfig over snake_case generation_config when
	// normalizing structured-output response schemas for v1internal.
	var genCfg map[string]any
	if cfg, ok := payload["generationConfig"].(map[string]any); ok {
		genCfg = cfg
	} else if cfg, ok := payload["generation_config"].(map[string]any); ok {
		genCfg = cfg
	}
	if genCfg != nil {
		if cleanAntigravitySchemaField(genCfg, "responseSchema", "responseSchema", "response_schema", "responseJsonSchema", "response_json_schema") {
			modified = true
		}
	}

	if !modified {
		return body, nil
	}

	return json.Marshal(payload)
}

// DropMixedBuiltinTools removes Google Search and code execution from a native
// request that also declares functions. v1internal rejects that mix with 400
// even when includeServerSideToolInvocations is set, so the client's own tools
// are kept. Other requests return their supplied bytes.
func DropMixedBuiltinTools(body []byte) ([]byte, error) {
	hasFunctions := false
	hasBuiltins := false
	builtins := []string{"googleSearch", "google_search", "codeExecution", "code_execution"}
	tools := gjson.GetBytes(body, "tools").Array()
	for _, tool := range tools {
		hasFunctions = hasFunctions || len(tool.Get("functionDeclarations").Array()) > 0 || len(tool.Get("function_declarations").Array()) > 0
		hasBuiltins = hasBuiltins || slices.ContainsFunc(builtins, func(key string) bool { return tool.Get(key).Exists() })
	}
	if !hasFunctions || !hasBuiltins {
		return body, nil
	}
	kept := make([]jsontext.Value, 0, len(tools))
	for _, tool := range tools {
		raw := tool.Raw
		for _, key := range builtins {
			var err error
			if raw, err = sjson.Delete(raw, key); err != nil {
				return nil, err
			}
		}
		if !tool.IsObject() || len(gjson.Parse(raw).Map()) > 0 {
			kept = append(kept, jsontext.Value(raw))
		}
	}
	encoded, err := wirejson.EncodeRawArray(kept)
	if err != nil {
		return nil, err
	}
	if body, err = sjson.SetRawBytes(body, "tools", encoded); err != nil {
		return nil, err
	}
	for _, path := range []string{"toolConfig.includeServerSideToolInvocations", "tool_config.include_server_side_tool_invocations"} {
		if body, err = sjson.DeleteBytes(body, path); err != nil {
			return nil, err
		}
	}
	return body, nil
}

// FillFunctionCallIDs gives every functionCall and its functionResponse the same
// id when either side lacks one. A call without id takes the one of its response,
// or one derived from its position, which stays stable across turns. Some Gemini
// clients drop these ids when they replay history, while the Claude models behind
// v1internal require them. A response that answers no call stays as it was sent.
func FillFunctionCallIDs(body []byte) ([]byte, error) {
	if !bytes.Contains(body, []byte(`"functionCall"`)) {
		return body, nil
	}
	type toolPart struct {
		*gemini.ToolPart
		path string // JSON path of the id
		call bool   // functionCall rather than functionResponse
	}
	var parts []toolPart
	var waves gemini.ToolWaves
	for ci, content := range gjson.GetBytes(body, "contents").Array() {
		waves.BeginContent(content.Get("role").String() == "model")
		for pi, part := range content.Get("parts").Array() {
			field, value := "functionCall", part.Get("functionCall")
			if !value.IsObject() {
				field, value = "functionResponse", part.Get("functionResponse")
			}
			if !value.IsObject() {
				continue
			}
			tool := toolPart{
				ToolPart: &gemini.ToolPart{Name: value.Get("name").String(), ID: value.Get("id").String()},
				path:     fmt.Sprintf("contents.%d.parts.%d.%s.id", ci, pi, field),
				call:     field == "functionCall",
			}
			if strings.TrimSpace(tool.ID) == "" {
				tool.ID, tool.Derived = fmt.Sprintf("call_%d_%d", ci, pi), true
			}
			if tool.call {
				waves.AddCall(tool.ToolPart)
			} else {
				waves.AddResponse(tool.ToolPart)
			}
			parts = append(parts, tool)
		}
	}
	waves.Settle()
	for _, part := range parts {
		if !part.Derived || !part.call && !part.Paired {
			continue
		}
		var err error
		if body, err = sjson.SetBytes(body, part.path, part.ID); err != nil {
			return nil, err
		}
	}
	return body, nil
}

// cleanAntigravitySchemaField selects the first map-valued schema among
// candidateKeys in container, runs undefined removal and Antigravity schema
// cleanup on it, stores the result under targetKey, and deletes every other
// candidate key so mutually exclusive schema aliases never coexist. When no
// map-valued schema exists, any nil alias key other than targetKey is deleted
// so null JSON Schema aliases do not leak to v1internal. It reports whether
// container was modified.
func cleanAntigravitySchemaField(container map[string]any, targetKey string, candidateKeys ...string) bool {
	var selected map[string]any
	for _, key := range candidateKeys {
		if m, ok := container[key].(map[string]any); ok {
			selected = m
			break
		}
	}
	if selected == nil {
		// Strip explicit null JSON Schema aliases even when no object schema
		// is present so v1internal never receives unrecognized null keys.
		removedAlias := false
		for _, key := range candidateKeys {
			if key == targetKey {
				continue
			}
			if val, exists := container[key]; exists && val == nil {
				delete(container, key)
				removedAlias = true
			}
		}
		return removedAlias
	}

	gemini.DeepCleanUndefined(selected)
	cleaned := gemini.CleanJSONSchema(selected)
	// Remove every candidate alias before writing targetKey so v1internal
	// never receives both parameters and parametersJsonSchema simultaneously.
	for _, key := range candidateKeys {
		delete(container, key)
	}
	container[targetKey] = cleaned
	return true
}
