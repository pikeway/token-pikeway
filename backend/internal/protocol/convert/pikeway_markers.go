package convert

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_markers.go preserves task text sharing a part with source-only protocol metadata.

func pikewayClientMarkerRemainder(part ir.Part) (ir.Part, bool) {
	_, remainder, found := strings.Cut(part.Text, "\n")
	if !found || remainder == "" {
		return ir.Part{}, false
	}
	part.Text = remainder
	return part, true
}
