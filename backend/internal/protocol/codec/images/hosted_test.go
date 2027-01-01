package images

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// hosted_test.go verifies the hosted image event projection.

// TestHostedEventUsageIsOneLine keeps a pretty-printed usage object inside
// the single data line of its event.
func TestHostedEventUsageIsOneLine(t *testing.T) {
	out := &ir.ImageOutput{
		CreatedAt: 1,
		ToolUsage: jsontext.Value("{\n  \"input_tokens\": 1\n}"),
		Parts:     []ir.Part{{Kind: ir.PartMedia, Media: &ir.Media{Type: ir.MediaImage, Source: ir.MediaSourceBase64, MIME: "image/png", Data: "YQ=="}}},
	}
	frame, _, err := EncodeHostedEvent(out, 0, "image_generation", "", ir.Runtime{})
	require.NoError(t, err)
	require.NotContains(t, string(frame.Data), "\n")
	require.EqualValues(t, 1, gjson.GetBytes(frame.Data, "usage.input_tokens").Int())
}
