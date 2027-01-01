package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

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
