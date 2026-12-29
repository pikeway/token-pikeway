package provider

import "github.com/TokenFlux/TokenRouter/internal/provider/modelrules"

// pikeway_antigravity_model.go is a Pikeway addition.

// pikewayServedModels names what Antigravity serves (2026-12-26) in place of names
// clients still send and it answers with 404. 3.8 Flash has one variant left, and
// the official client's web search in API key mode always asks for 3.1 Flash Lite.
var pikewayServedModels = map[string]string{
	"gemini-3.8-flash-high":   "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-medium": "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-low":    "gemini-3.8-flash-tiered",
	"gemini-3.1-flash-lite":   "gemini-3.5-flash-lite",
}

// pikewayServedModel applies pikewayServedModels to a name without a configured
// mapping, unless the provider's whitelist refuses the replacement.
func pikewayServedModel(model string, allows func(string) bool) string {
	if served := pikewayServedModels[modelrules.NormalizeAntigravityModel(model)]; served != "" && allows(served) {
		return served
	}
	return model
}
