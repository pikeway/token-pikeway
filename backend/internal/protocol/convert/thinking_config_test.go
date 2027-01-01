package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// thinking_config_test.go checks how conflicting thinking controls resolve to
// one intent, which intents a target refuses, and when thinking text is requested.

// TestNormalizeThinking covers every control and the rule that an off switch wins.
func TestNormalizeThinking(t *testing.T) {
	budget := func(n int64) *int64 { return &n }
	for name, tc := range map[string]struct {
		rc      *ir.ReasoningConfig
		dialect ir.Dialect
		want    ThinkingConfig
	}{
		"absent":                    {nil, ir.Dialect{}, ThinkingConfig{}},
		"summary only":              {&ir.ReasoningConfig{Summary: "auto"}, ir.Dialect{}, ThinkingConfig{}},
		"effort none":               {&ir.ReasoningConfig{Effort: " None "}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"none beats enabled":        {&ir.ReasoningConfig{Mode: "enabled", BudgetTokens: budget(10240), Effort: "none"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"none beats adaptive":       {&ir.ReasoningConfig{Mode: "adaptive", Effort: "none"}, ir.Dialect{StripEffort: true}, ThinkingConfig{Mode: ThinkingModeNone}},
		"disabled beats effort":     {&ir.ReasoningConfig{Mode: "disabled", Effort: "high"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"zero budget beats enabled": {&ir.ReasoningConfig{Mode: "enabled", BudgetTokens: budget(0)}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"budget keeps level":        {&ir.ReasoningConfig{BudgetTokens: budget(4096), Effort: "high"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeBudget, Budget: 4096, Level: "high"}},
		"dynamic budget":            {&ir.ReasoningConfig{BudgetTokens: budget(-1)}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeAuto}},
		"enabled alone":             {&ir.ReasoningConfig{Mode: "enabled"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeAuto}},
		"level spelling":            {&ir.ReasoningConfig{Effort: "extra_high"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeLevel, Level: "xhigh"}},
		"stripped effort":           {&ir.ReasoningConfig{Effort: "high"}, ir.Dialect{StripEffort: true}, ThinkingConfig{}},
	} {
		require.Equal(t, tc.want, NormalizeThinking(tc.rc, tc.dialect), name)
	}
}

// TestApplyThinking checks that only models known not to think refuse thinking.
func TestApplyThinking(t *testing.T) {
	cannotThink := ir.Dialect{Reasoning: ir.ReasoningCapabilities{Supported: new(false)}}
	for _, mode := range []ThinkingMode{ThinkingModeAuto, ThinkingModeBudget, ThinkingModeLevel} {
		require.ErrorIs(t, ApplyThinking(ThinkingConfig{Mode: mode}, cannotThink), ErrThinkingUnsupported)
		require.NoError(t, ApplyThinking(ThinkingConfig{Mode: mode}, ir.Dialect{}))
	}
	for _, mode := range []ThinkingMode{ThinkingModeUnset, ThinkingModeNone} {
		require.NoError(t, ApplyThinking(ThinkingConfig{Mode: mode}, cannotThink))
	}
	require.ErrorContains(t, ApplyThinking(ThinkingConfig{Mode: ThinkingModeLevel, Level: "ultra"}, ir.Dialect{}), "not supported")
}

// TestRequestedThinkingTextReachesClaude checks that a client asking for
// reasoning text gets it from Claude models that otherwise return empty thinking
// blocks, and that no other request changes.
func TestRequestedThinkingTextReachesClaude(t *testing.T) {
	yes, no := true, false
	byDefault := ir.ReasoningCapabilities{ControlsKnown: true, Supported: &yes, Efforts: []string{"low", "medium", "high"}}
	optIn := byDefault
	optIn.OptIn = true
	budget := ir.ReasoningCapabilities{ControlsKnown: true, Supported: &yes, Budget: true, BudgetMin: 1024, OptIn: true}
	unsupported := ir.ReasoningCapabilities{Supported: &no}

	responses := func(reasoning string) string {
		return `{"model":"m","input":"hi","reasoning":` + reasoning + `}`
	}
	gemini := func(config string) string {
		return `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":` + config + `}}`
	}
	for name, tc := range map[string]struct {
		client protocol.ProtocolID
		body   string
		caps   ir.ReasoningCapabilities
		shown  bool   // whether the model returns thinking text without being asked
		want   string // expected thinking object, or empty for none
	}{
		"summary on a model that thinks by default": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"effort":"high","summary":"auto"}`), caps: byDefault,
			want: `{"type":"adaptive","display":"summarized"}`,
		},
		"summary without effort": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"summary":"detailed"}`), caps: byDefault,
			want: `{"type":"adaptive","display":"summarized"}`,
		},
		"summary at low effort": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"effort":"low","summary":"concise"}`), caps: byDefault,
			want: `{"type":"adaptive","display":"summarized"}`,
		},
		"effort alone keeps the model default": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"effort":"high"}`), caps: byDefault,
			want: `{"type":"adaptive"}`,
		},
		"summary does not start thinking on an opt-in model": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"effort":"low","summary":"auto"}`), caps: optIn,
		},
		"effort none stays without thinking": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"effort":"none","summary":"auto"}`), caps: byDefault,
		},
		"model without thinking": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"summary":"auto"}`), caps: unsupported,
		},
		"model that shows thinking anyway": {
			client: protocol.ProtocolOpenAIResponses, body: responses(`{"effort":"high","summary":"auto"}`), caps: byDefault, shown: true,
			want: `{"type":"adaptive"}`,
		},
		"Gemini includeThoughts": {
			client: protocol.ProtocolGeminiGenerateContent, body: gemini(`{"thinkingLevel":"high","includeThoughts":true}`), caps: optIn,
			want: `{"type":"adaptive","display":"summarized"}`,
		},
		"Gemini includeThoughts with a budget": {
			client: protocol.ProtocolGeminiGenerateContent, body: gemini(`{"thinkingBudget":2048,"includeThoughts":true}`), caps: budget,
			want: `{"type":"enabled","budget_tokens":2048,"display":"summarized"}`,
		},
		"Gemini includeThoughts false": {
			client: protocol.ProtocolGeminiGenerateContent, body: gemini(`{"thinkingLevel":"high","includeThoughts":false}`), caps: optIn,
			want: `{"type":"adaptive"}`,
		},
		"Chat effort does not ask for text": {
			client: protocol.ProtocolOpenAIChatCompletions,
			body:   `{"model":"m","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`, caps: byDefault,
			want: `{"type":"adaptive"}`,
		},
		"Messages client keeps its own choice": {
			client: protocol.ProtocolAnthropicMessages,
			body:   `{"model":"m","max_tokens":9000,"thinking":{"type":"adaptive","display":"omitted"},"messages":[{"role":"user","content":"hi"}]}`, caps: byDefault,
			want: `{"type":"adaptive","display":"omitted"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			ex, err := NewExchange([]byte(tc.body), Options{
				Route: Route{
					Client: tc.client, Upstream: protocol.ProtocolAnthropicMessages,
					Dialect: ir.Dialect{Reasoning: tc.caps, HidesThinking: !tc.shown},
				},
				ClientModel: "m",
			})
			require.NoError(t, err)
			up, err := ex.UpstreamRequest()
			require.NoError(t, err)
			thinking := gjson.GetBytes(up, "thinking")
			if tc.want == "" {
				require.False(t, thinking.Exists(), string(up))
				return
			}
			require.JSONEq(t, tc.want, thinking.Raw)
		})
	}
}
