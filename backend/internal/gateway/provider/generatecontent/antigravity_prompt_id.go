package generatecontent

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
)

// antigravity_prompt_id.go tracks the original provider of prompt_id within one
// gateway request across cross-account failover attempts. The origin is fixed by
// the first attempt that carries a telemetry request ID, so retries on that
// provider (including A->B->A returns) keep native prompt_id while attempts on
// other providers remap it per target account. State is bounded in size and age
// and never keyed by client-supplied headers alone.

const (
	antigravityPromptOriginMaxEntries = 4096
	antigravityPromptOriginTTL        = 15 * time.Minute
)

var antigravityPromptOrigins = struct {
	mu      sync.Mutex
	entries map[string]antigravityPromptOriginEntry
}{entries: make(map[string]antigravityPromptOriginEntry)}

type antigravityPromptOriginEntry struct {
	providerID int64     // provider selected by the first attempt for this request
	lastSeen   time.Time // last attempt observation, for idle expiry
}

// antigravityPromptIDCrossAccount reports whether providerID differs from the
// first provider observed for ctx's internal request ID, recording that first
// provider when unseen. Contexts without a request ID return false.
// @project-doc docs/interfaces/antigravity_upstream.md#antigravity_native_execution
func antigravityPromptIDCrossAccount(ctx context.Context, providerID int64) bool {
	if ctx == nil {
		return false
	}
	requestID, _ := ctx.Value(telemetry.RequestID).(string)
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return false
	}

	now := time.Now()
	antigravityPromptOrigins.mu.Lock()
	defer antigravityPromptOrigins.mu.Unlock()
	if entry, ok := antigravityPromptOrigins.entries[requestID]; ok && now.Sub(entry.lastSeen) <= antigravityPromptOriginTTL {
		entry.lastSeen = now
		antigravityPromptOrigins.entries[requestID] = entry
		return entry.providerID != providerID
	}

	if len(antigravityPromptOrigins.entries) >= antigravityPromptOriginMaxEntries {
		evictAntigravityPromptOriginsLocked(now)
	}
	antigravityPromptOrigins.entries[requestID] = antigravityPromptOriginEntry{providerID: providerID, lastSeen: now}
	return false
}

// evictAntigravityPromptOriginsLocked removes expired entries, and when the map
// is still at capacity evicts the oldest idle entries. Caller holds the lock.
func evictAntigravityPromptOriginsLocked(now time.Time) {
	for key, entry := range antigravityPromptOrigins.entries {
		if now.Sub(entry.lastSeen) > antigravityPromptOriginTTL {
			delete(antigravityPromptOrigins.entries, key)
		}
	}
	for len(antigravityPromptOrigins.entries) >= antigravityPromptOriginMaxEntries {
		var oldestKey string
		var oldest time.Time
		for key, entry := range antigravityPromptOrigins.entries {
			if oldestKey == "" || entry.lastSeen.Before(oldest) {
				oldestKey, oldest = key, entry.lastSeen
			}
		}
		if oldestKey == "" {
			return
		}
		delete(antigravityPromptOrigins.entries, oldestKey)
	}
}
