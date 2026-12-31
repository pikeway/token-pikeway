package pricing

import (
	"slices"
	"strings"
)

// context_cache.go prices storage of explicit Gemini context caches. The model
// catalogue has no storage price, so the official rates are kept here.
// https://ai.google.dev/gemini-api/docs/pricing

const (
	geminiProStoragePrice   = 4.5e-6 // USD per token-hour
	geminiFlashStoragePrice = 1e-6   // USD per token-hour, Flash-Lite included
)

// GeminiCacheStoragePrice returns USD per token-hour, or zero for a model
// without a published storage rate.
func GeminiCacheStoragePrice(model string) float64 {
	parts := strings.Split(strings.ToLower(model[strings.LastIndex(model, "/")+1:]), "-")
	switch {
	case parts[0] != "gemini":
		return 0
	case slices.Contains(parts, "pro"):
		return geminiProStoragePrice
	case slices.Contains(parts, "flash"):
		return geminiFlashStoragePrice
	}
	return 0
}
