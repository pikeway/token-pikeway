package convert

import "github.com/TokenFlux/TokenRouter/internal/protocol/ir"

// pikeway_output_floor.go resolves explicit Responses conversion floors from pure route data.

func pikewayApplyResponsesOutputFloor(req *ir.Request, dialect ir.Dialect) {
	floor := int64(minResponsesMaxOutputTokens)
	if value := dialect.Pikeway.MinResponsesOutputTokens; value != nil {
		floor = max(0, *value)
	}
	if req.MaxOutputTokens != nil && *req.MaxOutputTokens > 0 && *req.MaxOutputTokens < floor {
		req.MaxOutputTokens = &floor
	}
}
