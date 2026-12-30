package openai

import (
	"encoding/json"
	"math"

	"github.com/tidwall/gjson"
)

// pikeway_cache_creation.go preserves compatible 5m/1h cache-write evidence across sparse observations.

// PikewayCacheCreationUsage holds raw compatible lifetime counts and their presence.
// Negative observations remain available to settlement anomaly classification.
type PikewayCacheCreationUsage struct {
	CacheCreation5mTokens int `json:"cache_creation_5m_tokens,omitempty"` // five-minute cache writes
	CacheCreation1hTokens int `json:"cache_creation_1h_tokens,omitempty"` // one-hour cache writes
	seen5m                bool
	seen1h                bool
}

// ReadPikewayCacheCreation reads only integer lifetime observations.
func ReadPikewayCacheCreation(value gjson.Result) PikewayCacheCreationUsage {
	var out PikewayCacheCreationUsage
	for _, field := range []struct {
		path  string
		count *int
		seen  *bool
	}{
		{"cache_creation.ephemeral_5m_input_tokens", &out.CacheCreation5mTokens, &out.seen5m},
		{"cache_creation.ephemeral_1h_input_tokens", &out.CacheCreation1hTokens, &out.seen1h},
	} {
		raw := value.Get(field.path)
		if raw.Type != gjson.Number {
			continue
		}
		// Validate the full integer spelling rather than gjson's truncating coercion.
		var n int
		if err := json.Unmarshal([]byte(raw.Raw), &n); err != nil {
			continue
		}
		*field.count, *field.seen = n, true
	}
	return out
}

// HasDetails distinguishes absent counts from explicitly reported zero buckets.
func (u PikewayCacheCreationUsage) HasDetails() bool {
	return u.seen5m || u.seen1h || u.CacheCreation5mTokens != 0 || u.CacheCreation1hTokens != 0
}

// HasTokens reports positive lifetime evidence even when the aggregate is missing.
func (u PikewayCacheCreationUsage) HasTokens() bool {
	return u.CacheCreation5mTokens > 0 || u.CacheCreation1hTokens > 0
}

// Observe merges supplied buckets and clears omitted details on an explicit zero write.
func (u *PikewayCacheCreationUsage) Observe(value gjson.Result) {
	current := ReadPikewayCacheCreation(value)
	if !current.HasDetails() &&
		(usageHasAny(value, cacheWriteDetailPaths...) || usageHasAny(value, cacheWriteAliasPaths...)) &&
		OpenAICacheCreationTokensFromUsage(value) == 0 {
		*u = PikewayCacheCreationUsage{}
		return
	}
	u.Merge(current)
}

// Merge replaces each supplied lifetime bucket without erasing omitted siblings.
func (u *PikewayCacheCreationUsage) Merge(current PikewayCacheCreationUsage) {
	if current.seen5m || current.CacheCreation5mTokens != 0 {
		u.CacheCreation5mTokens, u.seen5m = current.CacheCreation5mTokens, true
	}
	if current.seen1h || current.CacheCreation1hTokens != 0 {
		u.CacheCreation1hTokens, u.seen1h = current.CacheCreation1hTokens, true
	}
}

// Add accumulates independent contributions, preserving explicit bucket presence.
func (u *PikewayCacheCreationUsage) Add(current PikewayCacheCreationUsage) {
	u.CacheCreation5mTokens += current.CacheCreation5mTokens
	u.CacheCreation1hTokens += current.CacheCreation1hTokens
	u.seen5m = u.seen5m || current.seen5m
	u.seen1h = u.seen1h || current.seen1h
}

// Pointers returns detached valid lifetime counts for disjoint IR projection.
func (u PikewayCacheCreationUsage) Pointers() (short, long *int64) {
	if (u.seen5m || u.CacheCreation5mTokens != 0) && u.CacheCreation5mTokens >= 0 {
		short = new(int64(u.CacheCreation5mTokens))
	}
	if (u.seen1h || u.CacheCreation1hTokens != 0) && u.CacheCreation1hTokens >= 0 {
		long = new(int64(u.CacheCreation1hTokens))
	}
	return short, long
}

// EffectiveTotal selects one lifetime family; the aggregate is never added twice.
func (u PikewayCacheCreationUsage) EffectiveTotal(total int, details *CacheWriteTokensDetails) int {
	if total != 0 || details != nil {
		return EffectiveCacheWriteTokens(total, details)
	}
	short, long := max(u.CacheCreation5mTokens, 0), max(u.CacheCreation1hTokens, 0)
	if short > math.MaxInt-long {
		return math.MaxInt
	}
	return short + long
}

// PikewayHasCacheWriteTotal reports any supported aggregate write spelling.
func PikewayHasCacheWriteTotal(value gjson.Result) bool {
	return usageHasAny(value, cacheWriteDetailPaths...) || usageHasAny(value, cacheWriteAliasPaths...)
}

func pikewayPrepareAddCacheCreation(dst, src *ForwardUsage) {
	left := dst.PikewayCacheCreationUsage.EffectiveTotal(dst.CacheCreationInputTokens, dst.CacheWriteDetails)
	right := src.PikewayCacheCreationUsage.EffectiveTotal(src.CacheCreationInputTokens, src.CacheWriteDetails)
	if left > 0 && right > 0 && (dst.PikewayCacheCreationUsage.HasDetails() || src.PikewayCacheCreationUsage.HasDetails()) {
		dst.CacheCreationInputTokens, src.CacheCreationInputTokens = left, right
	}
}

func (a *UsageAccumulator) pikewayObserveCacheCreation(value gjson.Result) {
	a.pikewayCacheCreation.Observe(value)
	if a.rawCacheWriteTotal == 0 {
		a.usage.CacheCreationInputTokens = a.pikewayCacheCreation.EffectiveTotal(0, a.rawCacheWriteDetails)
	}
}

func pikewayApplyCacheCreation(previous, current *ForwardUsage, raw gjson.Result) {
	if !previous.PikewayCacheCreationUsage.HasDetails() || IsExplicitZeroOpenAIUsage(raw, *current) {
		return
	}
	if !usageHasAny(raw, "input_tokens", "prompt_tokens", "prompt_cache_miss_tokens") {
		current.InputTokens = previous.InputTokens
	}
	if !usageHasAny(raw, "output_tokens", "completion_tokens") {
		current.OutputTokens = previous.OutputTokens
	}
	if !usageHasAny(raw, cacheReadDetailPaths...) && !usageHasAny(raw, cacheReadAliasPaths...) {
		current.CacheReadInputTokens = previous.CacheReadInputTokens
	}
	if !usageHasAny(raw, cacheWriteDetailPaths...) && !usageHasAny(raw, cacheWriteAliasPaths...) {
		current.CacheCreationInputTokens = previous.CacheCreationInputTokens
	}
	current.PikewayCacheCreationUsage = previous.PikewayCacheCreationUsage
	current.PikewayCacheCreationUsage.Observe(raw)
	previous.PikewayCacheCreationUsage = current.PikewayCacheCreationUsage
}
