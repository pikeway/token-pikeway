package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	logger "github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
)

// pikeway_fingerprint_cache.go coordinates provider identity publication and separates
// confirmed absence from unavailable or corrupt cache data. Legacy caches are
// coordinated within this process; Redis additionally selects a distributed winner.
// Cache expiry still permits a later initialization and is not permanent storage.

var (
	// ErrFingerprintMissing is the explicit absence contract for cache adapters.
	// Legacy implementations may continue returning (nil, nil) for a miss.
	ErrFingerprintMissing = errors.New("fingerprint cache entry missing")
	// ErrFingerprintInvalid rejects present snapshots without a usable identity.
	ErrFingerprintInvalid = errors.New("fingerprint cache identity invalid")
	// ErrFingerprintIdentityConflict prevents updates from replacing another identity.
	ErrFingerprintIdentityConflict = errors.New("fingerprint cache identity changed")

	pikewayFingerprintLocks = struct {
		sync.Mutex
		entries map[int64]*pikewayFingerprintLock
	}{entries: make(map[int64]*pikewayFingerprintLock)}
)

// FingerprintCacheError preserves the underlying failure for errors.Is/As.
// Request builders can continue without selecting an unconfirmed replacement.
type FingerprintCacheError struct {
	ProviderID int64
	Operation  string
	Err        error
}

// FingerprintAtomicCache optionally extends legacy caches with distributed
// initialization and identity-preserving refresh. InitializeFingerprint returns
// the published winner, which may differ from the supplied candidate. Refresh
// must reject a missing entry or a different stored ClientID without writing.
type FingerprintAtomicCache interface {
	InitializeFingerprint(context.Context, int64, *Fingerprint) (*Fingerprint, error)
	RefreshFingerprint(context.Context, int64, *Fingerprint) error
}

type pikewayFingerprintLock struct {
	token chan struct{}
	users int
}

func (e *FingerprintCacheError) Error() string {
	return fmt.Sprintf("fingerprint cache %s for provider %d: %v", e.Operation, e.ProviderID, e.Err)
}

func (e *FingerprintCacheError) Unwrap() error { return e.Err }

func (s *RequestFingerprint) pikewayGetOrCreateFingerprint(ctx context.Context, providerID int64, headers http.Header) (*Fingerprint, error) {
	unlock, err := pikewayAcquireFingerprint(ctx, providerID)
	if err != nil {
		return nil, &FingerprintCacheError{providerID, "coordinate", err}
	}
	defer unlock()

	if s.cache == nil {
		return nil, &FingerprintCacheError{providerID, "read", errors.New("cache unavailable")}
	}
	cached, err := s.cache.GetFingerprint(ctx, providerID)
	if err != nil && !errors.Is(err, ErrFingerprintMissing) {
		return nil, &FingerprintCacheError{providerID, "read", err}
	}
	if err == nil && cached != nil {
		return s.pikewayUseCachedFingerprint(ctx, providerID, headers, cached)
	}
	if err := ctx.Err(); err != nil {
		return nil, &FingerprintCacheError{providerID, "initialize", err}
	}

	// Only a confirmed miss reaches generation. Failed or ambiguous publication
	// never returns the candidate, even if a remote write might have succeeded.
	if clientUA := headers.Get("User-Agent"); clientUA != "" && !IsAcceptableFingerprintUserAgent(clientUA) {
		logger.LegacyPrintf("service.identity", "Rejected fingerprint user-agent for provider %d: %q (malformed or implausible version)", providerID, clientUA)
	}
	fp := s.createFingerprintFromHeaders(headers)
	fp.ClientID = GenerateClientID()
	fp.UpdatedAt = time.Now().Unix()
	if atomic, ok := s.cache.(FingerprintAtomicCache); ok {
		winner, err := atomic.InitializeFingerprint(ctx, providerID, fp)
		if err != nil {
			return nil, &FingerprintCacheError{providerID, "initialize", err}
		}
		return s.pikewayUseCachedFingerprint(ctx, providerID, headers, winner)
	}
	if err := s.cache.SetFingerprint(ctx, providerID, fp); err != nil {
		return nil, &FingerprintCacheError{providerID, "initialize", err}
	}
	return pikewayCloneFingerprint(fp), nil
}

func (s *RequestFingerprint) pikewayUseCachedFingerprint(ctx context.Context, providerID int64, headers http.Header, cached *Fingerprint) (*Fingerprint, error) {
	if cached == nil || strings.TrimSpace(cached.ClientID) == "" {
		return nil, &FingerprintCacheError{providerID, "decode", ErrFingerprintInvalid}
	}
	cached = pikewayCloneFingerprint(cached)
	clientUA := headers.Get("User-Agent")
	uaAcceptable := IsAcceptableFingerprintUserAgent(clientUA) && !isAnotherClientFingerprint(clientUA, headers.Get("X-Stainless-Lang"))
	needWrite := false
	// Log rejected client versions only when they would otherwise upgrade
	// the cache; expected third-party traffic does not need per-request logs.
	if !uaAcceptable && clientUA != "" && !hasClaudeCLIThirdPartyMarker(clientUA) && IsNewerVersion(clientUA, cached.UserAgent) {
		logger.LegacyPrintf("service.identity",
			"Rejected fingerprint user-agent for provider %d: %q (malformed, third-party, not Claude Code, or implausible version)",
			providerID, clientUA)
	}

	ofAnotherClient := isAnotherClientFingerprint(cached.UserAgent, cached.StainlessLang)
	if ofAnotherClient || !IsAcceptableFingerprintUserAgent(cached.UserAgent) {
		// Repair unacceptable cached identity before checking lazy renewal so
		// continued traffic cannot keep a poisoned value solely by renewing.
		poisonedUA := cached.UserAgent
		if ofAnotherClient {
			clientID := cached.ClientID
			*cached = pikewayDefaultFingerprint()
			cached.ClientID = clientID
		}
		if uaAcceptable {
			MergeHeadersIntoFingerprint(cached, headers)
		} else {
			cached.UserAgent = pikewayDefaultFingerprint().UserAgent
		}
		needWrite = true
		logger.LegacyPrintf("service.identity",
			"Replaced unacceptable cached fingerprint for provider %d: %q -> %q",
			providerID, poisonedUA, cached.UserAgent)
	} else if uaAcceptable && IsNewerVersion(clientUA, cached.UserAgent) {
		// A version upgrade merges the client's supplied SDK fields into
		// cached identity. Omitted SDK headers keep their cached values,
		// maintaining that provider's selected header set.
		MergeHeadersIntoFingerprint(cached, headers)
		needWrite = true
		logger.LegacyPrintf("service.identity", "Updated fingerprint for provider %d: %s (merge update)", providerID, clientUA)
	}

	// Shared postcondition for heal, upgrade, and healthy cache hits so the
	// first persisted result never carries a version below the runtime floor.
	if flooredUA, changed := floorClaudeCLIUserAgentVersion(cached.UserAgent); changed {
		cached.UserAgent = flooredUA
		needWrite = true
		logger.LegacyPrintf("service.identity", "Floored cached fingerprint claude-cli version for provider %d: %s", providerID, flooredUA)
	}

	if !needWrite && time.Since(time.Unix(cached.UpdatedAt, 0)) > 24*time.Hour {
		needWrite = true
	}
	if needWrite {
		cached.UpdatedAt = time.Now().Unix()
		var err error
		if atomic, ok := s.cache.(FingerprintAtomicCache); ok {
			err = atomic.RefreshFingerprint(ctx, providerID, cached)
		} else {
			err = s.cache.SetFingerprint(ctx, providerID, cached)
		}
		if err != nil {
			return nil, &FingerprintCacheError{providerID, "refresh", err}
		}
	}
	return cached, nil
}

// Locks are keyed by provider across service instances, including legacy cache
// wrappers. Entries exist only while owned or awaited; unrelated providers can
// progress independently. No identity is retained locally after the operation.
func pikewayAcquireFingerprint(ctx context.Context, providerID int64) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pikewayFingerprintLocks.Lock()
	entry := pikewayFingerprintLocks.entries[providerID]
	if entry == nil {
		entry = &pikewayFingerprintLock{token: make(chan struct{}, 1)}
		entry.token <- struct{}{}
		pikewayFingerprintLocks.entries[providerID] = entry
	}
	entry.users++
	pikewayFingerprintLocks.Unlock()

	drop := func() {
		pikewayFingerprintLocks.Lock()
		entry.users--
		if entry.users == 0 {
			delete(pikewayFingerprintLocks.entries, providerID)
		}
		pikewayFingerprintLocks.Unlock()
	}
	select {
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	case <-entry.token:
		unlock := func() {
			entry.token <- struct{}{}
			drop()
		}
		if err := ctx.Err(); err != nil {
			unlock()
			return nil, err
		}
		return unlock, nil
	}
}
