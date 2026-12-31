package antigravity

import (
	"bytes"
	"encoding/json"
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// payload_test.go tests Antigravity payload identity patching, system identity
// neutralization, and schema cleanup contracts.

// TestDefaultMappingIsEmpty checks the built-in mapping supplied to routing and
// the admin endpoint. An allocated empty map lets the endpoint return an empty
// JSON object.
func TestDefaultMappingIsEmpty(t *testing.T) {
	if DefaultAntigravityModelMapping == nil || len(DefaultAntigravityModelMapping) != 0 {
		t.Fatalf("expected an allocated empty mapping, got %#v", DefaultAntigravityModelMapping)
	}
}

// TestApplyThinkingModelSuffix compares enabled and disabled thinking across
// base, suffixed, and unrelated models. Only the enabled Sonnet base name
// gains a suffix in these fixtures.
func TestApplyThinkingModelSuffix(t *testing.T) {
	tests := []struct {
		name            string // human-readable table case name
		mappedModel     string // input mapped model name
		thinkingEnabled bool   // input thinking selection flag
		expected        string // expected selected model name
	}{
		{
			name:            "thinking disabled - claude-sonnet-4-5 unchanged",
			mappedModel:     "claude-sonnet-4-5",
			thinkingEnabled: false,
			expected:        "claude-sonnet-4-5",
		},
		{
			name:            "thinking disabled - other model unchanged",
			mappedModel:     "claude-opus-4-6-thinking",
			thinkingEnabled: false,
			expected:        "claude-opus-4-6-thinking",
		},

		{
			name:            "thinking enabled - claude-sonnet-4-5 becomes thinking version",
			mappedModel:     "claude-sonnet-4-5",
			thinkingEnabled: true,
			expected:        "claude-sonnet-4-5-thinking",
		},

		{
			name:            "thinking enabled - claude-sonnet-4-5-thinking unchanged",
			mappedModel:     "claude-sonnet-4-5-thinking",
			thinkingEnabled: true,
			expected:        "claude-sonnet-4-5-thinking",
		},
		{
			name:            "thinking enabled - claude-opus-4-6-thinking unchanged",
			mappedModel:     "claude-opus-4-6-thinking",
			thinkingEnabled: true,
			expected:        "claude-opus-4-6-thinking",
		},
		{
			name:            "thinking enabled - gemini model unchanged",
			mappedModel:     "gemini-3-flash",
			thinkingEnabled: true,
			expected:        "gemini-3-flash",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ApplyThinkingModelSuffix(tt.mappedModel, tt.thinkingEnabled)
			if result != tt.expected {
				t.Errorf("applyThinkingModelSuffix(%q, %v) = %q, want %q",
					tt.mappedModel, tt.thinkingEnabled, result, tt.expected)
			}
		})
	}
}

// TestInjectIdentityPatchToGeminiRequestWithPrompt exercises custom prompt
// replacement, blank fallback to default identity, pre-marked request bypass,
// and lossless 64-bit integer retention. Every non-marked input must prepend
// exactly one identity part while preserving trailing user instructions and raw numbers.
func TestInjectIdentityPatchToGeminiRequestWithPrompt(t *testing.T) {
	raw := []byte(`{"systemInstruction":{"parts":[{"text":"Follow repo rules."}]},"contents":[{"role":"user","parts":[{"functionCall":{"name":"check","args":{"id":9007199254740993}}}]}]}`)

	patchedCustom, err := InjectIdentityPatchToGeminiRequestWithPrompt(raw, "  Custom admin Antigravity prompt.  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	sCustom := string(patchedCustom)
	if !strings.Contains(sCustom, `"Custom admin Antigravity prompt."`) {
		t.Fatalf("expected custom prompt in %s", sCustom)
	}
	if !strings.Contains(sCustom, `"Follow repo rules."`) {
		t.Fatalf("expected existing instruction retained in %s", sCustom)
	}
	if !strings.Contains(sCustom, "9007199254740993") {
		t.Fatalf("expected 64-bit integer preserved in %s", sCustom)
	}

	patchedDefault, err := InjectIdentityPatchToGeminiRequestWithPrompt(raw, "   ")
	if err != nil {
		t.Fatalf("unexpected error on blank custom prompt: %v", err)
	}
	if !strings.Contains(string(patchedDefault), "You are Antigravity") {
		t.Fatalf("expected default identity patch on blank prompt, got %s", string(patchedDefault))
	}

	premarked := []byte(`{"systemInstruction":{"parts":[{"text":"You are Antigravity already."}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	unchanged, err := InjectIdentityPatchToGeminiRequestWithPrompt(premarked, "Custom replacement")
	if err != nil {
		t.Fatalf("unexpected error on premarked payload: %v", err)
	}
	if string(unchanged) != string(premarked) {
		t.Fatalf("expected premarked payload unchanged, got %s", string(unchanged))
	}
}

// TestCleanGeminiRequest_MigratesJSONSchemaAliasesAndPreservesUnmodifiedBytes
// exercises CleanGeminiRequest across parametersJsonSchema, snake_case
// parameters_json_schema, mutually exclusive parameters precedence,
// generationConfig.responseJsonSchema migration, and no-op requests. Migrated
// schemas must land under parameters or responseSchema with alias keys deleted,
// boolean enums preserved as boolean properties, and schema-less payloads
// returned as identical bytes.
func TestCleanGeminiRequest_MigratesJSONSchemaAliasesAndPreservesUnmodifiedBytes(t *testing.T) {
	raw := []byte(`{
		"contents": [{"role": "user", "parts": [{"text": "create a worktree"}]}],
		"tools": [
			{
				"functionDeclarations": [
					{
						"name": "mcp__codex_tui_create_worktree",
						"parametersJsonSchema": {
							"$schema": "https://json-schema.org/draft/2020-12/schema",
							"type": "object",
							"additionalProperties": false,
							"properties": {
								"allowAsync": {
									"type": "boolean",
									"enum": [true]
								},
								"label": {
									"type": "string",
									"enum": ["", "main"]
								},
								"emptyEnum": {
									"type": "string",
									"enum": [""]
								}
							},
							"required": ["allowAsync"]
						}
					},
					{
						"name": "prefer_parameters",
						"parameters": {
							"type": "object",
							"properties": {
								"kept": {"type": "string", "additionalProperties": false}
							}
						},
						"parametersJsonSchema": {
							"type": "object",
							"properties": {
								"ignored": {"type": "string"}
							}
						}
					}
				]
			},
			{
				"function_declarations": [
					{
						"name": "snake_case_tool",
						"parameters_json_schema": {
							"type": "object",
							"properties": {},
							"additionalProperties": false
						}
					}
				]
			}
		],
		"generationConfig": {
			"responseMimeType": "application/json",
			"responseJsonSchema": {
				"type": "object",
				"additionalProperties": false,
				"properties": {
					"ok": {"type": "boolean", "enum": [true]}
				},
				"required": ["ok"]
			}
		}
	}`)

	cleanedBytes, err := CleanGeminiRequest(raw)
	if err != nil {
		t.Fatalf("CleanGeminiRequest returned error: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(cleanedBytes, &decoded); err != nil {
		t.Fatalf("unmarshal cleaned request: %v", err)
	}

	tools := mustSlice(t, decoded["tools"])
	if len(tools) != 2 {
		t.Fatalf("expected 2 tool entries, got %#v", decoded["tools"])
	}

	firstDecls := mustSlice(t, mustMap(t, tools[0])["functionDeclarations"])
	mcpDecl := mustMap(t, firstDecls[0])
	if _, hasAlias := mcpDecl["parametersJsonSchema"]; hasAlias {
		t.Fatalf("expected parametersJsonSchema removed, got %#v", mcpDecl)
	}
	mcpParams := mustMap(t, mcpDecl["parameters"])
	if _, hasAdditional := mcpParams["additionalProperties"]; hasAdditional {
		t.Fatalf("expected additionalProperties stripped, got %#v", mcpParams)
	}
	mcpProps := mustMap(t, mcpParams["properties"])
	allowAsync := mustMap(t, mcpProps["allowAsync"])
	if allowAsync["type"] != "boolean" {
		t.Fatalf("expected allowAsync type boolean, got %#v", allowAsync)
	}
	if _, hasEnum := allowAsync["enum"]; hasEnum {
		t.Fatalf("expected allowAsync enum removed, got %#v", allowAsync)
	}
	if allowAsync["description"] != "[Constraint: enum: true]" {
		t.Fatalf("expected allowAsync description hint, got %#v", allowAsync["description"])
	}
	labelProp := mustMap(t, mcpProps["label"])
	labelEnum := mustSlice(t, labelProp["enum"])
	if len(labelEnum) != 1 || labelEnum[0] != "main" {
		t.Fatalf("expected empty enum entry stripped from label, got %#v", labelEnum)
	}
	emptyEnumProp := mustMap(t, mcpProps["emptyEnum"])
	if _, hasEnum := emptyEnumProp["enum"]; hasEnum {
		t.Fatalf("expected empty-only enum deleted, got %#v", emptyEnumProp)
	}

	preferDecl := mustMap(t, firstDecls[1])
	if _, hasAlias := preferDecl["parametersJsonSchema"]; hasAlias {
		t.Fatalf("expected duplicate parametersJsonSchema removed, got %#v", preferDecl)
	}
	preferProps := mustMap(t, mustMap(t, preferDecl["parameters"])["properties"])
	if _, hasKept := preferProps["kept"]; !hasKept {
		t.Fatalf("expected parameters to take precedence over parametersJsonSchema, got %#v", preferProps)
	}
	if _, hasIgnored := preferProps["ignored"]; hasIgnored {
		t.Fatalf("expected parametersJsonSchema ignored when parameters exists, got %#v", preferProps)
	}

	snakeDecls := mustSlice(t, mustMap(t, tools[1])["function_declarations"])
	snakeDecl := mustMap(t, snakeDecls[0])
	if _, hasAlias := snakeDecl["parameters_json_schema"]; hasAlias {
		t.Fatalf("expected parameters_json_schema removed, got %#v", snakeDecl)
	}
	snakeProps := mustMap(t, mustMap(t, snakeDecl["parameters"])["properties"])
	if _, hasReason := snakeProps["reason"]; !hasReason {
		t.Fatalf("expected empty object migrated from parameters_json_schema to inject reason, got %#v", snakeProps)
	}

	genCfg := mustMap(t, decoded["generationConfig"])
	if _, hasAlias := genCfg["responseJsonSchema"]; hasAlias {
		t.Fatalf("expected responseJsonSchema removed, got %#v", genCfg)
	}
	respSchema := mustMap(t, genCfg["responseSchema"])
	okProp := mustMap(t, mustMap(t, respSchema["properties"])["ok"])
	if okProp["type"] != "boolean" || okProp["description"] != "[Constraint: enum: true]" {
		t.Fatalf("unexpected cleaned responseSchema ok property: %#v", okProp)
	}

	noSchema := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"googleSearch":{}}]}`)
	untouched, err := CleanGeminiRequest(noSchema)
	if err != nil {
		t.Fatalf("unexpected error on schema-less request: %v", err)
	}
	if !bytes.Equal(untouched, noSchema) {
		t.Fatalf("expected schema-less request bytes unchanged, got %s", string(untouched))
	}

	snakeAndNullRaw := []byte(`{
		"contents": [{"role": "user", "parts": [{"text": "check null aliases"}]}],
		"tools": [{"functionDeclarations": [{"name": "null_alias_tool", "parametersJsonSchema": null}]}],
		"generation_config": {
			"response_json_schema": {
				"type": "object",
				"properties": {"done": {"type": "boolean", "enum": [false]}}
			}
		}
	}`)
	snakeAndNullBytes, err := CleanGeminiRequest(snakeAndNullRaw)
	if err != nil {
		t.Fatalf("CleanGeminiRequest failed on snake_case/null aliases: %v", err)
	}
	var snakeAndNullDecoded map[string]any
	if err := json.Unmarshal(snakeAndNullBytes, &snakeAndNullDecoded); err != nil {
		t.Fatalf("unmarshal snake/null cleaned request: %v", err)
	}
	nullDecl := mustMap(t, mustSlice(t, mustMap(t, mustSlice(t, snakeAndNullDecoded["tools"])[0])["functionDeclarations"])[0])
	if _, hasAlias := nullDecl["parametersJsonSchema"]; hasAlias {
		t.Fatalf("expected null parametersJsonSchema removed, got %#v", nullDecl)
	}
	if _, hasParams := nullDecl["parameters"]; hasParams {
		t.Fatalf("expected no synthetic parameters from null alias, got %#v", nullDecl)
	}
	snakeGenCfg := mustMap(t, snakeAndNullDecoded["generation_config"])
	if _, hasAlias := snakeGenCfg["response_json_schema"]; hasAlias {
		t.Fatalf("expected response_json_schema removed, got %#v", snakeGenCfg)
	}
	doneProp := mustMap(t, mustMap(t, mustMap(t, snakeGenCfg["responseSchema"])["properties"])["done"])
	if doneProp["type"] != "boolean" || doneProp["description"] != "[Constraint: enum: false]" {
		t.Fatalf("unexpected cleaned snake_case responseSchema done property: %#v", doneProp)
	}
}

// mustMap asserts that v is a decoded JSON object map and fails the test
// immediately when the assertion does not hold.
func mustMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected JSON object map, got %T (%#v)", v, v)
	}
	return m
}

// mustSlice asserts that v is a decoded JSON array slice and fails the test
// immediately when the assertion does not hold.
func mustSlice(t *testing.T, v any) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("expected JSON array slice, got %T (%#v)", v, v)
	}
	return s
}

// TestDropMixedBuiltinTools checks that only a request with both functions and
// built-in tools changes, and that functions and their configuration survive.
func TestDropMixedBuiltinTools(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{
			"mixed", `{"tools":[{"googleSearch":{}},{"functionDeclarations":[{"name":"ls"}],"codeExecution":{}}],"toolConfig":{"includeServerSideToolInvocations":true,"functionCallingConfig":{"mode":"ANY"}}}`,
			`{"tools":[{"functionDeclarations":[{"name":"ls"}]}],"toolConfig":{"functionCallingConfig":{"mode":"ANY"}}}`,
		},
		{"search only", `{"tools":[{"googleSearch":{}}]}`, `{"tools":[{"googleSearch":{}}]}`},
		{"functions only", `{"tools":[{"functionDeclarations":[{"name":"ls"}]}]}`, `{"tools":[{"functionDeclarations":[{"name":"ls"}]}]}`},
	} {
		got, err := DropMixedBuiltinTools([]byte(tc.in))
		if err != nil || string(got) != tc.want {
			t.Fatalf("%s: got %s, %v; want %s", tc.name, got, err, tc.want)
		}
	}
}

// TestFillFunctionCallIDs replays history without ids. Responses must pair with the
// calls of the latest model turn by name and order, and supplied ids must not change.
func TestFillFunctionCallIDs(t *testing.T) {
	in := `{"contents":[{"role":"user","parts":[{"text":"hi"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"ls"}},{"functionCall":{"name":"cat"}},{"functionCall":{"name":"ls"}},{"functionCall":{"name":"own","id":"keep"}}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"cat"}},{"functionResponse":{"name":"ls"}},{"functionResponse":{"name":"ls"}},{"functionResponse":{"name":"own","id":"keep"}},{"functionResponse":{"name":"stray"}}]}]}`
	want := `{"contents":[{"role":"user","parts":[{"text":"hi"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"ls","id":"call_1_0"}},{"functionCall":{"name":"cat","id":"call_1_1"}},{"functionCall":{"name":"ls","id":"call_1_2"}},{"functionCall":{"name":"own","id":"keep"}}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"cat","id":"call_1_1"}},{"functionResponse":{"name":"ls","id":"call_1_0"}},{"functionResponse":{"name":"ls","id":"call_1_2"}},{"functionResponse":{"name":"own","id":"keep"}},{"functionResponse":{"name":"stray"}}]}]}`
	got, err := FillFunctionCallIDs([]byte(in))
	if err != nil || string(got) != want {
		t.Fatalf("got %s, %v; want %s", got, err, want)
	}
}

// TestFillFunctionCallIDsMixed covers histories where only one side of a pair
// carries an id and parallel calls spread over several contents entries.
func TestFillFunctionCallIDsMixed(t *testing.T) {
	for name, tt := range map[string]struct{ in, want string }{
		"call takes the id of its response": {
			`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"ls"}}]},{"role":"user","parts":[{"functionResponse":{"name":"ls","id":"r1"}}]}]}`,
			`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"ls","id":"r1"}}]},{"role":"user","parts":[{"functionResponse":{"name":"ls","id":"r1"}}]}]}`,
		},
		"response takes the id of its call": {
			`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"ls","id":"c1"}}]},{"role":"user","parts":[{"functionResponse":{"name":"ls"}}]}]}`,
			`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"ls","id":"c1"}}]},{"role":"user","parts":[{"functionResponse":{"name":"ls","id":"c1"}}]}]}`,
		},
		"parallel calls in separate entries": {
			`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"ls"}}]},{"role":"model","parts":[{"functionCall":{"name":"cat"}}]},{"role":"user","parts":[{"functionResponse":{"name":"ls"}}]},{"role":"user","parts":[{"functionResponse":{"name":"cat"}}]}]}`,
			`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"ls","id":"call_0_0"}}]},{"role":"model","parts":[{"functionCall":{"name":"cat","id":"call_1_0"}}]},{"role":"user","parts":[{"functionResponse":{"name":"ls","id":"call_0_0"}}]},{"role":"user","parts":[{"functionResponse":{"name":"cat","id":"call_1_0"}}]}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := FillFunctionCallIDs([]byte(tt.in))
			if err != nil || string(got) != tt.want {
				t.Fatalf("got %s, %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestNeutralizeSystemIdentity(t *testing.T) {
	const attribution = "x-anthropic-billing-header: cc_version=2.1.271.4bf; cc_entrypoint=claude-desktop-3p;"
	tests := []struct {
		name string
		text string
		want string
	}{
		{"agent sdk opener", "You are a Claude agent, built on Anthropic's Claude Agent SDK. You are naming a coding session.", "You are an AI agent. You are naming a coding session."},
		{"cli opener", "You are Claude Code, Anthropic's official CLI for Claude. Help with engineering tasks.", "You are an AI agent. Help with engineering tasks."},
		{"leading whitespace", "\n  You are a Claude agent, built on Anthropic's Claude Agent SDK.\nRest.", "You are an AI agent.\nRest."},
		{"mention inside instructions", "Follow CLAUDE.md. Prefer claude-sonnet-4-6 for long tasks.", "Follow CLAUDE.md. Prefer claude-sonnet-4-6 for long tasks."},
		{"opener not at start", "Example: You are a Claude agent, built on Anthropic's Claude Agent SDK.", "Example: You are a Claude agent, built on Anthropic's Claude Agent SDK."},
		{"ordinary text", "Keep these instructions.", "Keep these instructions."},
		{"Codex GPT 5", "You are Codex, based on GPT-5. Keep GPT-5 model ids.", "You are an AI agent. Keep GPT-5 model ids."},
		{"Codex GPT 5.6", "You are Codex, a coding agent based on GPT-5.6.\nKeep indentation.", "You are an AI agent.\nKeep indentation."},
		{"Codex GPT 6", "You are Codex, based on GPT-6.", "You are an AI agent."},
		{"Codex GPT 6 agent", "You are Codex, an agent based on GPT-6. Rest.", "You are an AI agent. Rest."},
		{"CLI comma", "You are GPT-5.6 running in the Codex CLI, a terminal-based coding assistant.", "You are an AI agent, a terminal-based coding assistant."},
		{"Codex model suffix", "You are Codex, based on GPT-5.6-Codex. Rest.", "You are an AI agent. Rest."},
		{"CLI GPT 5.6", "You are GPT-5.6 running in the Codex CLI. Rest.", "You are an AI agent. Rest."},
		{"CLI GPT 6", " \nYou are GPT-6 running in the Codex CLI\nRest.", "You are an AI agent.\nRest."},
		{"Claude CLI", "You are Claude Code, Anthropic's official CLI for Claude. Rest.", "You are an AI agent. Rest."},
		{"Claude SDK", "You are a Claude agent, built on Anthropic's Claude Agent SDK. Rest.", "You are an AI agent. Rest."},
		{"attribution before GPT", attribution + "\r\nYou are Codex, based on GPT-6. Rest.", "You are an AI agent. Rest."},
		{"quoted GPT", `"You are Codex, based on GPT-6."`, `"You are Codex, based on GPT-6."`},
		{"later GPT", "Example:\nYou are GPT-6 running in the Codex CLI.", "Example:\nYou are GPT-6 running in the Codex CLI."},
		{"vendor mentions", "Use OpenAI GPT-5.6 and Anthropic Claude; preserve gpt-6.", "Use OpenAI GPT-5.6 and Anthropic Claude; preserve gpt-6."},
		{"not identity", "You are Codex, do not claim to be based on GPT-6.", "You are Codex, do not claim to be based on GPT-6."},
		{"model token boundary", "You are Codex, based on GPT-6example.", "You are Codex, based on GPT-6example."},
		{"Codex versionless", "You are Codex, a coding agent.", "You are an AI agent."},
		{"Codex versionless instructions", "You are Codex, a coding agent. Keep all instructions.\n  Preserve indentation.\n", "You are an AI agent. Keep all instructions.\n  Preserve indentation.\n"},
		{"Codex versionless whitespace", " \t\r\nYou are Codex, a coding agent.\r\n\tKeep indentation.", "You are an AI agent.\r\n\tKeep indentation."},
		{"Codex versionless case", "you are codex, a coding agent. Rest.", "You are an AI agent. Rest."},
		{"attribution before versionless", attribution + "\r\nYou are Codex, a coding agent. Rest.", "You are an AI agent. Rest."},
		{"quoted versionless", `"You are Codex, a coding agent."`, `"You are Codex, a coding agent."`},
		{"later versionless", "Example:\nYou are Codex, a coding agent.", "Example:\nYou are Codex, a coding agent."},
		{"versionless mention", "Explain You are Codex, a coding agent.", "Explain You are Codex, a coding agent."},
		{"versionless missing period", "You are Codex, a coding agent", "You are Codex, a coding agent"},
		{"versionless longer sentence", "You are Codex, a coding agent helping with tests.", "You are Codex, a coding agent helping with tests."},
		{"versionless longer word", "You are Codex, a coding agentic assistant.", "You are Codex, a coding agentic assistant."},
		{"versionless period boundary", "You are Codex, a coding agent.example", "You are Codex, a coding agent.example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, neutralizeSystemIdentity(tt.text))
		})
	}
}

func TestStripClaudeAttribution(t *testing.T) {
	const attribution = "x-anthropic-billing-header: cc_version=2.1.271.4bf; cc_entrypoint=claude-desktop-3p;"
	tests := []struct {
		name string
		text string
		want string
	}{
		{"metadata only", attribution, ""},
		{"metadata with newline", attribution + "\n", ""},
		{"leading whitespace", " \t\n" + attribution, ""},
		{"following instructions", attribution + "\nKeep these instructions.", "Keep these instructions."},
		{"CRLF", attribution + "\r\n  Keep indentation.\n", "  Keep indentation.\n"},
		{"CR", attribution + "\rKeep these instructions.", "Keep these instructions."},
		{"blank lines preserved", attribution + "\n\nKeep these instructions.", "\nKeep these instructions."},
		{"ordinary text", "  Keep these instructions.\n", "  Keep these instructions.\n"},
		{"no colon", "x-anthropic-billing-header keep", "x-anthropic-billing-header keep"},
		{"different field", "x-anthropic-billing-header-extra: keep", "x-anthropic-billing-header-extra: keep"},
		{"quoted within instructions", "Explain this metadata: " + attribution, "Explain this metadata: " + attribution},
		{"later line", "Example:\n" + attribution, "Example:\n" + attribution},
		{"no space after colon", "x-anthropic-billing-header:value\nNext.", "Next."},
		{"attribution before antigravity identity", "x-anthropic-billing-header: cc_version=example;\nYou are Antigravity. Keep this identity.", "You are Antigravity. Keep this identity."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, stripClaudeAttribution(tt.text))
			require.Equal(t, tt.want, neutralizeSystemIdentity(tt.text))
		})
	}
}

func TestInjectIdentityPatchToGeminiRequest_SystemIdentity(t *testing.T) {
	const identity = "You are Codex, based on GPT-6."
	const otherStale = "You are Claude Code, Anthropic's official CLI for Claude."
	const mention = "Example: You are GPT-5.6 running in the Codex CLI."
	const quoted = `"You are Codex, based on GPT-6."`
	const userText = "Does Claude Code support claude-sonnet-4-6?"

	for _, tc := range []struct {
		name      string
		parts     []map[string]any
		wantParts []string
	}{
		{
			name:      "native identity then stale",
			parts:     []map[string]any{{"text": "You are Antigravity."}, {"text": identity}, {"text": otherStale}, {"text": mention}, {"text": quoted}},
			wantParts: []string{"You are Antigravity.", "You are an AI agent.", "You are an AI agent.", mention, quoted},
		},
		{
			name:      "benign then stale",
			parts:     []map[string]any{{"text": "Keep GPT-5.6 and Claude ids."}, {"text": identity}},
			wantParts: []string{antigravityIdentity, "Keep GPT-5.6 and Claude ids.", "You are an AI agent."},
		},
		{
			name: "attribution hides neither identity nor cleanup",
			parts: []map[string]any{
				{"text": "x-anthropic-billing-header: cc_version=example;\nYou are Antigravity. Keep this identity."},
				{"text": identity},
			},
			wantParts: []string{"You are Antigravity. Keep this identity.", "You are an AI agent."},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rawParts := make([]map[string]any, 0, len(tc.parts)+1)
			for _, p := range tc.parts {
				cp := make(map[string]any, len(p)+1)
				maps.Copy(cp, p)
				rawParts = append(rawParts, cp)
			}
			rawParts = append(rawParts, map[string]any{"text": identity, "custom": "preserved"})
			wantParts := append(append([]string{}, tc.wantParts...), "You are an AI agent.")

			body, err := json.Marshal(map[string]any{
				"systemInstruction": map[string]any{"parts": rawParts},
				"contents":          []map[string]any{{"role": "user", "parts": []map[string]string{{"text": userText}}}},
				"tools":             []map[string]any{{"functionDeclarations": []map[string]string{{"name": "example", "description": identity}}}},
			})
			require.NoError(t, err)
			got, err := InjectIdentityPatchToGeminiRequest(body)
			require.NoError(t, err)

			var gotTexts []string
			for _, part := range gjson.GetBytes(got, "systemInstruction.parts").Array() {
				gotTexts = append(gotTexts, part.Get("text").String())
			}
			require.Equal(t, wantParts, gotTexts)
			require.Equal(t, "preserved", gjson.GetBytes(got, "systemInstruction.parts."+strconv.Itoa(len(wantParts)-1)+".custom").String())
			require.JSONEq(t, gjson.GetBytes(body, "contents").Raw, gjson.GetBytes(got, "contents").Raw)
			require.JSONEq(t, gjson.GetBytes(body, "tools").Raw, gjson.GetBytes(got, "tools").Raw)

			again, err := InjectIdentityPatchToGeminiRequest(got)
			require.NoError(t, err)
			require.Equal(t, string(got), string(again))

			untouched := []byte(`{"systemInstruction":{"parts":[{"text":"You are Antigravity. Keep this."},{"text":"Plain task."}]},"contents":[]}`)
			out, err := InjectIdentityPatchToGeminiRequest(untouched)
			require.NoError(t, err)
			require.Equal(t, string(untouched), string(out))
		})
	}
}

func TestInjectIdentityPatchToGeminiRequestWithPrompt_SystemIdentity(t *testing.T) {
	const identity = "You are a Claude agent, built on Anthropic's Claude Agent SDK."
	const otherStale = "You are Codex, a coding agent."
	body := []byte(`{"systemInstruction":{"parts":[{"text":"You are Antigravity. Existing."},{"text":"` + identity + `","custom":"preserved"},{"text":"` + otherStale + `"}]},"contents":[{"role":"user","parts":[{"text":"` + identity + `"},{"functionCall":{"name":"f","args":{"id":9007199254740993}}}]},{"role":"user","parts":[{"text":"` + identity + `"}]}]}`)

	got, err := InjectIdentityPatchToGeminiRequestWithPrompt(body, "Custom replacement")
	require.NoError(t, err)
	require.Equal(t, "You are Antigravity. Existing.", gjson.GetBytes(got, "systemInstruction.parts.0.text").String())
	require.Equal(t, "You are an AI agent.", gjson.GetBytes(got, "systemInstruction.parts.1.text").String())
	require.Equal(t, "preserved", gjson.GetBytes(got, "systemInstruction.parts.1.custom").String())
	require.Equal(t, "You are an AI agent.", gjson.GetBytes(got, "systemInstruction.parts.2.text").String())
	require.Equal(t, int64(3), gjson.GetBytes(got, "systemInstruction.parts.#").Int(), "native identity present: do not prepend another identity part")
	require.Contains(t, string(got), "9007199254740993")
	require.JSONEq(t, gjson.GetBytes(body, "contents").Raw, gjson.GetBytes(got, "contents").Raw)

	again, err := InjectIdentityPatchToGeminiRequestWithPrompt(got, "Custom replacement")
	require.NoError(t, err)
	require.Equal(t, string(got), string(again))

	unmarked := []byte(`{"systemInstruction":{"parts":[{"text":"` + identity + `"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	patched, err := InjectIdentityPatchToGeminiRequestWithPrompt(unmarked, "  Custom admin Antigravity prompt.  ")
	require.NoError(t, err)
	require.Equal(t, int64(2), gjson.GetBytes(patched, "systemInstruction.parts.#").Int())
	require.Equal(t, "Custom admin Antigravity prompt.", gjson.GetBytes(patched, "systemInstruction.parts.0.text").String())
	require.Equal(t, "You are an AI agent.", gjson.GetBytes(patched, "systemInstruction.parts.1.text").String())

	withDefault, err := InjectIdentityPatchToGeminiRequestWithPrompt(unmarked, "")
	require.NoError(t, err)
	againPatched, err := InjectIdentityPatchToGeminiRequestWithPrompt(withDefault, "")
	require.NoError(t, err)
	require.Equal(t, string(withDefault), string(againPatched))
}

// TestWrapV1InternalRequestToolConfigDefault verifies the v1internal envelope
// always carries toolConfig when the inner request omits it or sends null,
// while explicit choices and snake_case aliases are preserved.
func TestWrapV1InternalRequestToolConfigDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{
			name: "reasoning model without tools",
			body: `{"model":"gemini-3.1-pro-high","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			want: `{"functionCallingConfig":{"mode":"VALIDATED"}}`,
		},
		{
			name: "null toolConfig filled",
			body: `{"toolConfig":null,"contents":[]}`,
			want: `{"functionCallingConfig":{"mode":"VALIDATED"}}`,
		},
		{
			name: "explicit toolConfig preserved",
			body: `{"toolConfig":{"functionCallingConfig":{"mode":"ANY"}}}`,
			want: `{"functionCallingConfig":{"mode":"ANY"}}`,
		},
		{
			name: "snake case alias preserved",
			body: `{"tool_config":{"functionCallingConfig":{"mode":"NONE"}}}`,
			want: `{"functionCallingConfig":{"mode":"NONE"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped, err := WrapV1InternalRequest("project-1", "gemini-3.1-pro-high", []byte(tc.body))
			require.NoError(t, err)
			inner := gjson.GetBytes(wrapped, "request")
			require.True(t, inner.Get("toolConfig").Exists() || inner.Get("tool_config").Exists())
			got := inner.Get("toolConfig")
			if !got.Exists() {
				got = inner.Get("tool_config")
			}
			require.JSONEq(t, tc.want, got.Raw)
			if tc.name == "reasoning model without tools" {
				require.False(t, inner.Get("toolConfig.includeServerSideToolInvocations").Exists())
			}
		})
	}
}

// TestWrapV1InternalRequestAfterMixedBuiltinDrop ensures dropping built-in
// tools does not strip or leave an unusable toolConfig envelope.
func TestWrapV1InternalRequestAfterMixedBuiltinDrop(t *testing.T) {
	raw := []byte(`{"tools":[{"functionDeclarations":[{"name":"fn"}]},{"googleSearch":{}}]}`)
	cleaned, err := DropMixedBuiltinTools(raw)
	require.NoError(t, err)
	require.NotContains(t, string(cleaned), "googleSearch")
	wrapped, err := WrapV1InternalRequest("project-1", "gemini-3.1-pro-high", cleaned)
	require.NoError(t, err)
	require.Equal(t, "VALIDATED", gjson.GetBytes(wrapped, `request.toolConfig.functionCallingConfig.mode`).String())
	require.False(t, gjson.GetBytes(wrapped, `request.toolConfig.includeServerSideToolInvocations`).Exists())
}
