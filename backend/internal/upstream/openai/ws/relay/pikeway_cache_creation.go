package openai_ws_v2

import (
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// pikeway_cache_creation.go retains compatible cache-write TTL evidence in native WebSocket turns.

func pikewayRelayHasCacheDetails(usage Usage) bool {
	return usage.CacheWriteDetails != nil || usage.PikewayCacheCreationUsage.HasDetails()
}

func pikewayRelayCacheCreation(previous Usage, current *Usage, raw gjson.Result) {
	counts, _ := openai.OpenAIUsageFromGJSON(raw)
	if openai.IsExplicitZeroOpenAIUsage(raw, counts) {
		return
	}
	current.PikewayCacheCreationUsage = previous.PikewayCacheCreationUsage
	current.PikewayCacheCreationUsage.Observe(raw)
	if !previous.PikewayCacheCreationUsage.HasDetails() {
		return
	}
	if !raw.Get("input_tokens").Exists() && !raw.Get("prompt_tokens").Exists() {
		current.InputTokens = previous.InputTokens
	}
	if !raw.Get("output_tokens").Exists() && !raw.Get("completion_tokens").Exists() {
		current.OutputTokens = previous.OutputTokens
	}
	if !raw.Get("input_tokens_details.cached_tokens").Exists() && !raw.Get("prompt_tokens_details.cached_tokens").Exists() {
		current.CacheReadInputTokens = previous.CacheReadInputTokens
	}
	if !openai.PikewayHasCacheWriteTotal(raw) {
		current.CacheCreationInputTokens = previous.CacheCreationInputTokens
	}
}

// PikewayForwardUsage copies a relay receipt into the shared accounting representation.
func (u Usage) PikewayForwardUsage() openai.ForwardUsage {
	return openai.ForwardUsage{
		PikewayCacheCreationUsage: u.PikewayCacheCreationUsage,
		InputTokens:               u.InputTokens, ImageInputTokens: u.ImageInputTokens,
		ImageCacheReadTokens: u.ImageCacheReadTokens, OutputTokens: u.OutputTokens,
		CacheCreationInputTokens: u.CacheCreationInputTokens, CacheWriteDetails: u.CacheWriteDetails,
		CacheReadInputTokens: u.CacheReadInputTokens, ImageOutputTokens: u.ImageOutputTokens,
	}
}
