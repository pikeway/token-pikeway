package convert

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_markers_test.go covers metadata-line removal without losing task suffixes or source coordinates.

func TestPikewayMixedMarkerParts(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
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
