package convert

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_markers.go preserves task text sharing a part with source-only protocol metadata.

func pikewayClientMarkerRemainder(part ir.Part) (ir.Part, bool) {
	end := strings.IndexAny(part.Text, "\r\n")
	if end < 0 {
		return ir.Part{}, false
	}
	start := end + 1
	if part.Text[end] == '\r' && start < len(part.Text) && part.Text[start] == '\n' {
		start++
	}
	if start == len(part.Text) {
		return ir.Part{}, false
	}
	part.Text = part.Text[start:]
	return part, true
}
