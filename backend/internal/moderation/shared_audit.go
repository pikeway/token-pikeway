package moderation

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// shared_audit.go lets synchronous checks of identical content share one
// external audit. Clients resend a turn after a timeout or run several agents
// on the same text, and each check otherwise waits for the audit provider.
//
// Only a complete audit without a hit is remembered. The key covers the whole
// audit configuration, so any saved change starts with an empty memory, and it
// frames every field by length, so text cannot imitate an image reference.

const (
	cleanAuditTTL        = 5 * time.Minute // validity of a remembered clean audit
	maxCleanAuditEntries = 8192            // remembered clean audits per process
)

// auditKey identifies one audit input under one configuration.
type auditKey [sha256.Size]byte

// sharedAudits holds running audits and recent clean ones. Its zero value is
// ready to use.
type sharedAudits struct {
	running singleflight.Group // audits other checks can join
	mu      sync.Mutex         // guards clean
	clean   map[auditKey]time.Time
}

// newAuditKey returns the key of an audit whose outcome other checks can use.
// It declines inputs with a remote image, because its content can change
// behind the same address.
func newAuditKey(cfg *ContentModerationConfig, input ContentModerationInput) (auditKey, bool) {
	for _, image := range input.ImageItems {
		if len(image.Reference) < 5 || !strings.EqualFold(image.Reference[:5], "data:") {
			return auditKey{}, false
		}
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return auditKey{}, false
	}
	hash := sha256.New()
	add := func(value []byte) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		_, _ = hash.Write(size[:])
		_, _ = hash.Write(value)
	}
	add(encoded)
	add([]byte(input.Text))
	for _, image := range input.ImageItems {
		add([]byte(image.Reference))
	}
	return auditKey(hash.Sum(nil)), true
}

// isClean reports whether the same audit recently completed without a hit.
func (a *sharedAudits) isClean(key auditKey, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	expires, ok := a.clean[key]
	return ok && now.Before(expires)
}

// remember stores a clean audit. A full memory first drops expired entries and
// then starts over, which only costs repeated audits.
func (a *sharedAudits) remember(key auditKey, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.clean) >= maxCleanAuditEntries {
		for existing, expires := range a.clean {
			if !now.Before(expires) {
				delete(a.clean, existing)
			}
		}
		if len(a.clean) >= maxCleanAuditEntries {
			a.clean = nil
		}
	}
	if a.clean == nil {
		a.clean = make(map[auditKey]time.Time)
	}
	a.clean[key] = now.Add(cleanAuditTTL)
}

// auditShared runs one audit for all checks waiting on key. The audit keeps its
// own deadline when the check that started it is canceled, and a canceled
// check stops waiting. Joined checks read the same result and must not modify it.
func (s *ContentModerationService) auditShared(ctx context.Context, cfg *ContentModerationConfig, input ContentModerationInput, key auditKey, trackKeyLoad bool) *contentModerationAuditResult {
	done := s.audits.running.DoChan(string(key[:]), func() (any, error) {
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), contentModerationAuditTotalTimeout)
		defer cancel()
		return s.auditContentModerationInput(auditCtx, cfg, input, trackKeyLoad), nil
	})
	select {
	case outcome := <-done:
		if result, ok := outcome.Val.(*contentModerationAuditResult); ok {
			return result
		}
	case <-ctx.Done():
	}
	return &contentModerationAuditResult{
		FailedUnits: []ContentModerationFailedUnit{{Type: "request", Error: publicContentModerationError(ctx.Err())}},
	}
}
