package convert

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_markers_test.go covers metadata-line removal without losing task suffixes or source coordinates.

func TestPikewayMixedMarkerParts(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n", "\r"} {
		t.Run(newline, func(t *testing.T) {
			marker := ir.Part{Kind: ir.PartText, Text: anthropicBillingHeaderPrefix + "source" + newline + "  Keep this task.\n\nAnd its final newline.\n"}
			req := &ir.Request{
				System: []ir.Part{{Kind: ir.PartText, Text: anthropicBillingHeaderPrefix + "only metadata"}, marker},
				Messages: []ir.Message{
					{Role: ir.RoleDeveloper, Parts: []ir.Part{marker}},
					{Role: ir.RoleUser, Parts: []ir.Part{marker}},
				},
			}
			coords := newSourceCoords(req)
			losses := stripClientMarkers(req, coords, Route{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolGeminiGenerateContent})
			require.Len(t, losses, 3)
			require.Len(t, req.System, 1)
			require.Equal(t, "  Keep this task.\n\nAnd its final newline.\n", req.System[0].Text)
			require.Equal(t, req.System[0].Text, req.Messages[0].Parts[0].Text)
			require.Equal(t, marker.Text, req.Messages[1].Parts[0].Text)
			require.Equal(t, "system[1]", coords.origSystemPath(0))
			require.Equal(t, "messages[0].parts[0]", coords.origPartPath(0, 0))
			require.Empty(t, stripClientMarkers(req, coords, Route{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolGeminiGenerateContent}))
		})
	}
}

func TestPikewayMixedMarkerExemptRoutes(t *testing.T) {
	for _, route := range []Route{
		{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolAnthropicMessages},
		{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolGeminiGenerateContent, Dialect: ir.Dialect{AllowBillingHeader: true}},
	} {
		req := &ir.Request{System: []ir.Part{{Kind: ir.PartText, Text: anthropicBillingHeaderPrefix + "source\nkeep task"}}}
		before := req.System[0].Text
		require.Empty(t, stripClientMarkers(req, newSourceCoords(req), route))
		require.Equal(t, before, req.System[0].Text)
	}
}

func TestPikewayMixedMarkerThroughExchange(t *testing.T) {
	const identity = "You are a client agent. Preserve the supplied task."
	const task = "Name this coding session.\nKeep every task line."
	const user = "Explain client metadata and preserve these exact user words."
	for _, source := range []protocol.ProtocolID{protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAIResponses} {
		for _, target := range []protocol.ProtocolID{protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAIResponses, protocol.ProtocolGeminiGenerateContent} {
			for _, mixed := range []bool{false, true} {
				t.Run(string(source)+"/"+string(target)+map[bool]string{false: "/separate", true: "/mixed"}[mixed], func(t *testing.T) {
					system := []map[string]string{{"type": "text", "text": anthropicBillingHeaderPrefix + "fixture"}, {"type": "text", "text": identity}, {"type": "text", "text": task}}
					if mixed {
						system = []map[string]string{{"type": "text", "text": anthropicBillingHeaderPrefix + "fixture\n" + identity + "\n" + task}}
					}
					var request any
					switch source {
					case protocol.ProtocolAnthropicMessages:
						request = map[string]any{"model": "test-model", "max_tokens": 32, "system": system, "messages": []any{map[string]any{"role": "user", "content": user}}}
					case protocol.ProtocolOpenAIChatCompletions:
						request = map[string]any{"model": "test-model", "messages": []any{map[string]any{"role": "system", "content": system}, map[string]any{"role": "user", "content": user}}}
					case protocol.ProtocolOpenAIResponses:
						parts := []map[string]string{}
						for _, p := range system {
							parts = append(parts, map[string]string{"type": "input_text", "text": p["text"]})
						}
						request = map[string]any{"model": "test-model", "input": []any{map[string]any{"role": "developer", "content": parts}, map[string]any{"role": "user", "content": user}}}
					}
					body, err := json.Marshal(request)
					require.NoError(t, err)
					ex, err := NewExchange(body, Options{Route: Route{Client: source, Upstream: target}, Runtime: ir.DefaultRuntime()})
					require.NoError(t, err)
					out, err := ex.UpstreamRequest()
					require.NoError(t, err)
					decoded, err := DecodeRequest(target, out)
					require.NoError(t, err)
					var instructions, userText strings.Builder
					for _, p := range decoded.System {
						_, _ = instructions.WriteString(p.Text)
					}
					for _, m := range decoded.Messages {
						for _, p := range m.Parts {
							if m.Role == ir.RoleSystem || m.Role == ir.RoleDeveloper {
								_, _ = instructions.WriteString(p.Text)
							}
							if m.Role == ir.RoleUser {
								_, _ = userText.WriteString(p.Text)
							}
						}
					}
					require.Contains(t, instructions.String(), identity)
					require.Contains(t, instructions.String(), task)
					require.Equal(t, user, userText.String())
				})
			}
		}
	}
}
