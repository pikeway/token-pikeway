package modelinput

import (
	"context"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_compatibility.go translates gateway snapshots into pure protocol options.

func pikewayConversionCompatibility(ctx context.Context, platform, model string) ir.PikewayCompatibility {
	value, ok := requeststate.PikewayCompatibilityFromContext(ctx)
	if !ok {
		return ir.PikewayCompatibility{}
	}
	floor := value.MinResponsesOutputTokens
	return ir.PikewayCompatibility{
		MinResponsesOutputTokens: &floor,
		OmitAutomaticIncludeThoughts: value.AntigravityGeminiOmitIncludeThoughts &&
			platform == "antigravity" && strings.HasPrefix(model, "gemini-"),
	}
}
