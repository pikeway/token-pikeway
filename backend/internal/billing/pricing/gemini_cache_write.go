package pricing

import (
	"strings"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/protocol/google"
)

// gemini_cache_write.go estimates the implicit cache writes of Gemini 4.
// Google charges them but reports only cached reads, so every uncached input
// token of a prompt long enough to be cached counts as written.
// https://ai.google.dev/gemini-api/docs/caching
// https://cloud.google.com/vertex-ai/generative-ai/pricing

const (
	geminiCacheWriteMultiplier = 1.25 // of the input rate of the applied service tier
	geminiCacheMinPromptTokens = 4096 // shorter prompts are never cached
)

// GeminiCacheWriteStart is when Google starts to charge. Google publishes only
// the date; its quota and billing days start at midnight Pacific time.
var GeminiCacheWriteStart = time.Date(2027, time.January, 12, 8, 0, 0, 0, time.UTC)

// GeminiChargesCacheWrite reports whether Google charges cache writes for
// request. The time of sending decides; at replaces it when it is unknown.
func GeminiChargesCacheWrite(request google.GenerationRequest, at time.Time) bool {
	if !request.SentAt.IsZero() {
		at = request.SentAt
	}
	if request.CacheWriteOff || at.Before(GeminiCacheWriteStart) || !isGemini4(request.Model) {
		return false
	}
	switch request.Surface {
	case google.GeminiAPISurface:
		return true
	case google.VertexSurface:
		// Vertex lists no cache-write price for these models.
		model := geminiModelName(request.Model)
		return !strings.HasPrefix(model, "gemini-4-carbon") && !strings.HasPrefix(model, "gemini-4-argon")
	}
	return false
}

// EstimatedGeminiCacheWriteTokens returns how many of the uncached prompt tokens
// count as written to the cache: all of them or none.
// @project-doc docs/domains/routing_and_billing.md#gemini_cache_write
func EstimatedGeminiCacheWriteTokens(request google.GenerationRequest, at time.Time, uncached, cached int) int {
	if uncached <= 0 || uncached+max(cached, 0) < geminiCacheMinPromptTokens || !GeminiChargesCacheWrite(request, at) {
		return 0
	}
	return uncached
}

// isGemini4 reports whether model belongs to the Gemini 4 generation, which also
// has names without the version number.
func isGemini4(model string) bool {
	model = geminiModelName(model)
	for _, prefix := range []string{"gemini-4-", "gemini-helium", "gemini-titanium"} {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
}

func geminiModelName(model string) string {
	return strings.ToLower(model[strings.LastIndexByte(model, '/')+1:])
}

// EstimatedWritePrice returns the published price of an estimated cache-write
// token from at on. It reports false when estimates cost plain input or use an
// administrator's cache-write price.
func (pricing *ModelPricing) EstimatedWritePrice(at time.Time) (float64, bool) {
	if pricing == nil || pricing.EstimatedWriteMultiplier == nil || pricing.CacheWritePriceConfigured || at.Before(GeminiCacheWriteStart) {
		return 0, false
	}
	return pricing.InputPricePerToken * *pricing.EstimatedWriteMultiplier, true
}

// estimatedWriteCost prices estimated writes from the input rates of the
// selected context and service tier. An administrator's input price has no
// multiplier, and a zero cache-write price only waives the surcharge: cards
// filled from a catalogue without write prices must not make input free.
func (tokens UsageTokens) estimatedWriteCost(pricing *ModelPricing, textRate, imageRate float64) float64 {
	tokens.InputTokens = EffectiveCacheWriteTotal(tokens)
	text, image := tokens.inputCosts(textRate, imageRate)
	multiplier := 1.0
	if value := pricing.EstimatedWriteMultiplier; value != nil && *value > 0 && !pricing.CacheWritePriceConfigured {
		multiplier = *value
	}
	if pricing.ImageInputPriceConfigured {
		return text*multiplier + image
	}
	return (text + image) * multiplier
}
