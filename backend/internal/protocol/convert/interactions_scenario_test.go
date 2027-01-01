package convert

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// TestInteractionsExchange checks that the shared stages keep a stateless
// conversation intact: the service refuses signatures, call IDs, or schemas that
// were changed on the way.
func TestInteractionsExchange(t *testing.T) {
	body := `{"model":"alias","input":[
			{"type":"user_input","content":[{"type":"text","text":"hi"}]},
			{"type":"thought","signature":"SIG_1"},
			{"type":"function_call","id":"call:odd/id","name":"look.up","arguments":{"n":1.0}},
			{"type":"function_result","call_id":"call:odd/id","name":"look.up","result":{"ok":true}}],
		"tools":[{"type":"function","name":"look.up","parameters":{"type":"object","properties":{"n":{"type":"number","exclusiveMinimum":0}},"additionalProperties":false}}],
		"generation_config":{"thinking_level":"high"}}`
	exchange, err := NewExchange([]byte(body), Options{
		Route: Route{
			Client: protocol.ProtocolGeminiInteractions, Upstream: protocol.ProtocolGeminiInteractions,
			Dialect: ir.Dialect{Name: "gemini", Tools: ir.ToolSupportFunction, SchemaDialect: ir.SchemaGemini, Reasoning: ir.ReasoningCapabilities{Supported: new(true)}},
		},
		ClientModel: "alias",
		Runtime:     ir.DefaultRuntime(),
	})
	require.NoError(t, err)
	require.False(t, exchange.Info().Stream)
	require.Equal(t, "high", exchange.Info().Effort)

	upstream, err := exchange.UpstreamRequest()
	require.NoError(t, err)
	require.Empty(t, exchange.Losses())
	want := strings.TrimSuffix(body, "}") + `,"store":false,"cache_control":{"mode":"off"}}`
	require.JSONEq(t, want, string(upstream))

	client, err := exchange.Response([]byte(`{"id":"v1_a","status":"completed","model":"gemini-4-pro","created":"2026-12-31T10:00:00Z","steps":[{"type":"thought","signature":"SIG_2"}],"usage":{"total_input_tokens":3}}`))
	require.NoError(t, err)
	require.Contains(t, string(client), `"signature":"SIG_2"`)
	require.Contains(t, string(client), `"model":"alias"`)

	stream := exchange.Stream()
	var out strings.Builder
	for _, event := range []string{
		`{"event_type":"interaction.created","interaction":{"id":"v1_a","status":"in_progress","model":"gemini-4-pro"}}`,
		`{"event_type":"step.start","index":0,"step":{"type":"thought"}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"thought_signature","signature":"SIG_3"}}`,
		`{"event_type":"step.stop","index":0}`,
		`{"event_type":"interaction.completed","interaction":{"id":"v1_a","status":"completed","usage":{"total_input_tokens":3,"total_output_tokens":2}}}`,
	} {
		frames, err := stream.Write(sse.Frame{Data: []byte(event)})
		require.NoError(t, err)
		for _, frame := range frames {
			_, _ = out.Write(frame.Data)
		}
	}
	require.Contains(t, out.String(), `"signature":"SIG_3"`)
	require.Equal(t, protocol.UsageValid, stream.Summary().UsageState)
	require.Equal(t, int64(2), stream.Summary().Usage.Output)
}

// TestInteractionsPairs checks that no other protocol converts to or from it.
func TestInteractionsPairs(t *testing.T) {
	for _, other := range []protocol.ProtocolID{
		protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolGeminiGenerateContent,
	} {
		_, ok := Lookup(protocol.ProtocolGeminiInteractions, other)
		require.False(t, ok)
		_, ok = Lookup(other, protocol.ProtocolGeminiInteractions)
		require.False(t, ok)
	}
}
