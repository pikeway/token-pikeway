package harness_regression

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// harness_thinking_scenario_test.go covers protocol/convert/thinking_config.go,
// the thinking rules of protocol/convert/dialect.go and the request codecs
// (capability 10, bugs 2 and 6). Dialects come from the embedded catalog.

// effortRequest asks for one named effort. max_tokens is far below every
// thinking budget, so an injected budget also shows up as an inflated limit.
func effortRequest(client protocol.ProtocolID, effort string) []byte {
	switch client {
	case messagesProtocol:
		return fmt.Appendf(nil, `{"model":"m","max_tokens":2000,"output_config":{"effort":%q},"messages":[{"role":"user","content":"hi"}]}`, effort)
	case responsesProtocol:
		return fmt.Appendf(nil, `{"model":"m","max_output_tokens":2000,"reasoning":{"effort":%q},"input":"hi"}`, effort)
	case chatProtocol:
		return fmt.Appendf(nil, `{"model":"m","max_completion_tokens":2000,"reasoning_effort":%q,"messages":[{"role":"user","content":"hi"}]}`, effort)
	default:
		return fmt.Appendf(nil, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":2000,"thinkingConfig":{"thinkingLevel":%q}}}`, effort)
	}
}

func messagesThinkingRequest(thinking string) []byte {
	return fmt.Appendf(nil, `{"model":"m","max_tokens":20000,"thinking":%s,"messages":[{"role":"user","content":"hi"}]}`, thinking)
}

func geminiThinkingRequest(thinking string) []byte {
	return fmt.Appendf(nil, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":20000,"thinkingConfig":%s}}`, thinking)
}

// TestThinkingConfig_Normalization decodes the thinking controls of every client
// protocol and checks the single intent they reduce to.
func TestThinkingConfig_Normalization(t *testing.T) {
	tests := []struct {
		name    string
		client  protocol.ProtocolID
		body    []byte
		dialect ir.Dialect
		want    convert.ThinkingConfig
	}{
		{name: "messages absent", client: messagesProtocol, body: minimalRequest(messagesProtocol, false)},
		{name: "messages disabled", client: messagesProtocol, body: messagesThinkingRequest(`{"type":"disabled"}`), want: convert.ThinkingConfig{Mode: convert.ThinkingModeNone}},
		{name: "messages budget", client: messagesProtocol, body: messagesThinkingRequest(`{"type":"enabled","budget_tokens":4096}`), want: convert.ThinkingConfig{Mode: convert.ThinkingModeBudget, Budget: 4096}},
		{name: "messages adaptive", client: messagesProtocol, body: messagesThinkingRequest(`{"type":"adaptive"}`), want: convert.ThinkingConfig{Mode: convert.ThinkingModeAuto}},
		{name: "messages effort", client: messagesProtocol, body: effortRequest(messagesProtocol, "max"), want: convert.ThinkingConfig{Mode: convert.ThinkingModeLevel, Level: "max"}},
		{name: "responses absent", client: responsesProtocol, body: minimalRequest(responsesProtocol, false)},
		{name: "responses none", client: responsesProtocol, body: effortRequest(responsesProtocol, "none"), want: convert.ThinkingConfig{Mode: convert.ThinkingModeNone}},
		{name: "responses medium", client: responsesProtocol, body: effortRequest(responsesProtocol, "medium"), want: convert.ThinkingConfig{Mode: convert.ThinkingModeLevel, Level: "medium"}},
		{name: "chat absent", client: chatProtocol, body: minimalRequest(chatProtocol, false)},
		{name: "chat none", client: chatProtocol, body: effortRequest(chatProtocol, "none"), want: convert.ThinkingConfig{Mode: convert.ThinkingModeNone}},
		{name: "chat xhigh", client: chatProtocol, body: effortRequest(chatProtocol, "xhigh"), want: convert.ThinkingConfig{Mode: convert.ThinkingModeLevel, Level: "xhigh"}},
		{name: "gemini absent", client: geminiProtocol, body: minimalRequest(geminiProtocol, false)},
		{name: "gemini zero budget", client: geminiProtocol, body: geminiThinkingRequest(`{"thinkingBudget":0}`), want: convert.ThinkingConfig{Mode: convert.ThinkingModeNone}},
		{name: "gemini dynamic budget", client: geminiProtocol, body: geminiThinkingRequest(`{"thinkingBudget":-1}`), want: convert.ThinkingConfig{Mode: convert.ThinkingModeAuto}},
		{name: "gemini budget", client: geminiProtocol, body: geminiThinkingRequest(`{"thinkingBudget":8192}`), want: convert.ThinkingConfig{Mode: convert.ThinkingModeBudget, Budget: 8192}},
		{name: "gemini level", client: geminiProtocol, body: geminiThinkingRequest(`{"thinkingLevel":"HIGH"}`), want: convert.ThinkingConfig{Mode: convert.ThinkingModeLevel, Level: "high"}},
		// The model name already encodes the effort, so only the off switch counts.
		{name: "effort encoded in the model", client: chatProtocol, body: effortRequest(chatProtocol, "high"), dialect: ir.Dialect{StripEffort: true}},
		{name: "none survives an encoded effort", client: chatProtocol, body: effortRequest(chatProtocol, "none"), dialect: ir.Dialect{StripEffort: true}, want: convert.ThinkingConfig{Mode: convert.ThinkingModeNone}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err := convert.DecodeRequest(tt.client, tt.body)
			require.NoError(t, err)
			require.Equal(t, tt.want, convert.NormalizeThinking(request.Reasoning, tt.dialect))
		})
	}

	t.Run("off wins over a contradicting control", func(t *testing.T) {
		budget, zero := int64(4096), int64(0)
		for name, config := range map[string]ir.ReasoningConfig{
			"enabled mode with effort none": {Mode: "enabled", BudgetTokens: &budget, Effort: "none"},
			"disabled mode with an effort":  {Mode: "disabled", Effort: "high"},
			"zero budget with an effort":    {BudgetTokens: &zero, Effort: "high"},
		} {
			t.Run(name, func(t *testing.T) {
				require.Equal(t, convert.ThinkingConfig{Mode: convert.ThinkingModeNone}, convert.NormalizeThinking(&config, ir.Dialect{}))
			})
		}
	})
}

// TestThinkingConfig_ReasoningEffortNone_DisablesThinking covers bug 2: effort
// none reached budget models as thinking enabled with 10240 tokens.
func TestThinkingConfig_ReasoningEffortNone_DisablesThinking(t *testing.T) {
	requests := []struct {
		name   string
		client protocol.ProtocolID
		body   []byte
	}{
		{"chat effort none", chatProtocol, effortRequest(chatProtocol, "none")},
		{"responses effort none", responsesProtocol, effortRequest(responsesProtocol, "none")},
		{"gemini zero budget", geminiProtocol, geminiThinkingRequest(`{"thinkingBudget":0}`)},
		{"gemini level none", geminiProtocol, effortRequest(geminiProtocol, "none")},
		// Some SDKs always enable thinking and add the effort next to it. The
		// injected budget of 10240 tokens came from this pair.
		{"chat effort none with thinking enabled", chatProtocol, []byte(`{"model":"m","max_completion_tokens":2000,"reasoning_effort":"none","thinking":{"type":"enabled"},"messages":[{"role":"user","content":"hi"}]}`)},
	}
	for _, model := range []string{"claude-sonnet-4-5", "claude-haiku-4-5"} {
		for _, request := range requests {
			t.Run(model+"/"+request.name, func(t *testing.T) {
				decoded, err := convert.DecodeRequest(request.client, request.body)
				require.NoError(t, err)
				config := convert.NormalizeThinking(decoded.Reasoning, claude(model).dialect(t, request.client, request.body))
				require.Equal(t, convert.ThinkingModeNone, config.Mode)
				require.Zero(t, config.Budget)

				out := upstreamRequest(t, request.client, claude(model), request.body)
				require.NotEqual(t, "enabled", gjson.GetBytes(out, "thinking.type").String(), string(out))
				require.False(t, gjson.GetBytes(out, "thinking.budget_tokens").Exists(), string(out))
				require.False(t, gjson.GetBytes(out, "output_config.effort").Exists(), string(out))
				require.NotNil(t, decoded.MaxOutputTokens)
				require.Equal(t, *decoded.MaxOutputTokens, gjson.GetBytes(out, "max_tokens").Int(), "no budget may be added to the limit")
			})
		}
	}

	t.Run("messages disabled reaches openai as none", func(t *testing.T) {
		body := messagesThinkingRequest(`{"type":"disabled"}`)
		require.JSONEq(t, `{"effort":"none"}`, gjson.GetBytes(upstreamRequest(t, messagesProtocol, gpt("gpt-5.4"), body), "reasoning").Raw)
		require.Equal(t, "none", gjson.GetBytes(upstreamRequest(t, messagesProtocol, gptChat("gpt-5.4"), body), "reasoning_effort").String())
	})
}

// TestThinkingConfig_UnsupportedModel_StripsThinking covers bug 6: Claude 3.5
// models rejected requests because conversion added thinking to them.
func TestThinkingConfig_UnsupportedModel_StripsThinking(t *testing.T) {
	for _, model := range []string{"claude-3-5-haiku-20241022", "claude-3-5-sonnet-20241022"} {
		for _, client := range []protocol.ProtocolID{chatProtocol, responsesProtocol, geminiProtocol} {
			for _, effort := range []string{"low", "medium", "high"} {
				t.Run(fmt.Sprintf("%s/%s/%s", model, client, effort), func(t *testing.T) {
					body := effortRequest(client, effort)
					dialect := claude(model).dialect(t, client, body)
					require.NotNil(t, dialect.Reasoning.Supported, "the catalog must state whether the model thinks")
					require.False(t, *dialect.Reasoning.Supported)

					out := upstreamRequest(t, client, claude(model), body)
					require.False(t, gjson.GetBytes(out, "thinking").Exists(), string(out))
					require.False(t, gjson.GetBytes(out, "output_config").Exists(), string(out))
					require.EqualValues(t, 2000, gjson.GetBytes(out, "max_tokens").Int(), "no budget may be added to the limit")
				})
			}
		}
	}

	t.Run("the removal is reported", func(t *testing.T) {
		unsupported := false
		dialect := ir.Dialect{Reasoning: ir.ReasoningCapabilities{Supported: &unsupported}}
		require.ErrorIs(t, convert.ApplyThinking(convert.ThinkingConfig{Mode: convert.ThinkingModeLevel, Level: "high"}, dialect), convert.ErrThinkingUnsupported)
		require.NoError(t, convert.ApplyThinking(convert.ThinkingConfig{Mode: convert.ThinkingModeNone}, dialect))
		require.NoError(t, convert.ApplyThinking(convert.ThinkingConfig{}, dialect))
	})

	t.Run("a supported model keeps thinking", func(t *testing.T) {
		out := upstreamRequest(t, chatProtocol, claude("claude-sonnet-4-5"), effortRequest(chatProtocol, "high"))
		require.JSONEq(t, `{"type":"enabled","budget_tokens":10240}`, gjson.GetBytes(out, "thinking").Raw)
	})
}

// TestThinkingConfig_ProtocolMapping maps efforts and budgets onto the controls
// each upstream model accepts.
func TestThinkingConfig_ProtocolMapping(t *testing.T) {
	t.Run("effort to a budget model", func(t *testing.T) {
		for effort, budget := range map[string]int64{"low": 1024, "medium": 4096, "high": 10240, "xhigh": 32768} {
			for _, client := range []protocol.ProtocolID{chatProtocol, responsesProtocol} {
				t.Run(fmt.Sprintf("%s/%s", client, effort), func(t *testing.T) {
					out := upstreamRequest(t, client, claude("claude-sonnet-4-5"), effortRequest(client, effort))
					require.Equal(t, "enabled", gjson.GetBytes(out, "thinking.type").String())
					require.Equal(t, budget, gjson.GetBytes(out, "thinking.budget_tokens").Int())
					require.False(t, gjson.GetBytes(out, "output_config").Exists(), "budget models reject an effort")
					require.Greater(t, gjson.GetBytes(out, "max_tokens").Int(), budget, "Anthropic requires max_tokens above the budget")
				})
			}
		}
	})

	t.Run("effort to an adaptive model", func(t *testing.T) {
		for _, effort := range []string{"medium", "high", "xhigh", "max"} {
			t.Run(effort, func(t *testing.T) {
				out := upstreamRequest(t, chatProtocol, claude("claude-opus-5-5"), effortRequest(chatProtocol, effort))
				require.JSONEq(t, `{"type":"adaptive"}`, gjson.GetBytes(out, "thinking").Raw, "these models reject a budget")
				require.Equal(t, effort, gjson.GetBytes(out, "output_config.effort").String())
				require.EqualValues(t, 2000, gjson.GetBytes(out, "max_tokens").Int())
			})
		}
	})

	// A named effort crosses unchanged. A bare budget has no OpenAI equivalent and
	// selects the gateway's default effort, so only its presence is checked.
	t.Run("messages to openai", func(t *testing.T) {
		for _, effort := range []string{"low", "medium", "high"} {
			t.Run(effort, func(t *testing.T) {
				body := effortRequest(messagesProtocol, effort)
				require.JSONEq(t, fmt.Sprintf(`{"effort":%q,"summary":"auto"}`, effort), gjson.GetBytes(upstreamRequest(t, messagesProtocol, gpt("gpt-5.4"), body), "reasoning").Raw)
				require.Equal(t, effort, gjson.GetBytes(upstreamRequest(t, messagesProtocol, gptChat("gpt-5.4"), body), "reasoning_effort").String())
			})
		}
		t.Run("budget keeps thinking on", func(t *testing.T) {
			out := upstreamRequest(t, messagesProtocol, gpt("gpt-5.4"), messagesThinkingRequest(`{"type":"enabled","budget_tokens":16000}`))
			require.NotContains(t, []string{"", "none"}, gjson.GetBytes(out, "reasoning.effort").String())
		})
	})

	t.Run("messages budget to gemini", func(t *testing.T) {
		out := upstreamRequest(t, messagesProtocol, gemini("gemini-2.5-pro"), messagesThinkingRequest(`{"type":"enabled","budget_tokens":4096}`))
		require.JSONEq(t, `{"thinkingBudget":4096,"includeThoughts":true}`, gjson.GetBytes(out, "generationConfig.thinkingConfig").Raw)
	})

	t.Run("gemini budget to claude", func(t *testing.T) {
		out := upstreamRequest(t, geminiProtocol, claude("claude-sonnet-4-5"), geminiThinkingRequest(`{"thinkingBudget":8192}`))
		require.JSONEq(t, `{"type":"enabled","budget_tokens":8192}`, gjson.GetBytes(out, "thinking").Raw)
	})

	t.Run("chat and responses share efforts", func(t *testing.T) {
		out := upstreamRequest(t, chatProtocol, gpt("gpt-5.4"), effortRequest(chatProtocol, "high"))
		require.Equal(t, "high", gjson.GetBytes(out, "reasoning.effort").String())
		out = upstreamRequest(t, responsesProtocol, gptChat("gpt-5.4"), effortRequest(responsesProtocol, "high"))
		require.Equal(t, "high", gjson.GetBytes(out, "reasoning_effort").String())
	})
}

// TestThinkingConfig_AutoMode keeps "the model decides" distinct from a fixed
// budget and from silence.
func TestThinkingConfig_AutoMode(t *testing.T) {
	adaptive := messagesThinkingRequest(`{"type":"adaptive"}`)
	dynamic := geminiThinkingRequest(`{"thinkingBudget":-1}`)

	t.Run("messages adaptive to gemini", func(t *testing.T) {
		out := upstreamRequest(t, messagesProtocol, gemini("gemini-2.5-pro"), adaptive)
		require.JSONEq(t, `{"thinkingBudget":-1,"includeThoughts":true}`, gjson.GetBytes(out, "generationConfig.thinkingConfig").Raw)
	})
	t.Run("gemini dynamic to an adaptive claude model", func(t *testing.T) {
		out := upstreamRequest(t, geminiProtocol, claude("claude-opus-5-5"), dynamic)
		require.JSONEq(t, `{"type":"adaptive"}`, gjson.GetBytes(out, "thinking").Raw)
	})
	t.Run("messages adaptive to responses", func(t *testing.T) {
		out := upstreamRequest(t, messagesProtocol, gpt("gpt-5.4"), adaptive)
		require.JSONEq(t, `{"effort":"medium","summary":"auto"}`, gjson.GetBytes(out, "reasoning").Raw)
	})
	t.Run("absent controls stay absent", func(t *testing.T) {
		for _, client := range []protocol.ProtocolID{chatProtocol, responsesProtocol, geminiProtocol} {
			for _, model := range []string{"claude-sonnet-4-5", "claude-opus-5-5", "claude-3-5-haiku-20241022"} {
				t.Run(fmt.Sprintf("%s/%s", client, model), func(t *testing.T) {
					out := upstreamRequest(t, client, claude(model), minimalRequest(client, false))
					require.False(t, gjson.GetBytes(out, "thinking").Exists(), string(out))
					require.False(t, gjson.GetBytes(out, "output_config").Exists(), string(out))
				})
			}
		}
	})
}
