package completion

import (
	"time"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// cache_write_estimate.go moves input tokens to the cache-write bucket when
// Google charges a write that its usage data does not report.

// estimateCacheWrite splits the prompt of a charged request. Totals stay the
// same, and a write count from the upstream always wins over the estimate. The
// stored lifetime is five minutes, the one Google applies to implicit caches.
// now dates a request whose time of sending is unknown.
func (r *Result) estimateCacheWrite(accounting protocol.InputAccounting, now func() time.Time) {
	u := &r.Usage
	if r.GoogleRequest.Surface == "" || u.CacheCreationInputTokens != 0 || u.CacheCreation5mTokens != 0 || u.CacheCreation1hTokens != 0 ||
		u.CacheCreation30mTokens != nil || u.CacheCreation12hTokens != nil {
		return
	}
	uncached := u.InputTokens
	if accounting == protocol.InputInclusive {
		uncached -= u.CacheReadInputTokens
	}
	written := pricing.EstimatedGeminiCacheWriteTokens(r.GoogleRequest, now().Add(-r.Duration), uncached, u.CacheReadInputTokens)
	if written == 0 {
		return
	}
	u.CacheCreationInputTokens, u.CacheCreation5mTokens, u.CacheWriteEstimated = written, written, true
	if accounting == protocol.InputDisjoint {
		u.InputTokens -= written
	}
}
