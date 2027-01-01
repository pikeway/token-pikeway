package anthropic

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_fingerprint_validation_test.go checks raw admission and failed-write cache ownership.

type pikewayBorrowedFingerprintCache struct {
	stubIdentityCache
	borrowed *Fingerprint
}

func (s *pikewayBorrowedFingerprintCache) GetFingerprint(context.Context, int64) (*Fingerprint, error) {
	return s.borrowed, nil
}

func (s *pikewayBorrowedFingerprintCache) SetFingerprint(context.Context, int64, *Fingerprint) error {
	return errors.New("storage unavailable")
}

func TestPikewayFingerprintRejectsRawControlBytes(t *testing.T) {
	for _, raw := range []string{"\nclaude-cli/2.1.22 (external, cli)", "claude-cli/2.1.22 (external, cli)\r", "claude-cli/2.1.22 (external,\x00cli)", "claude-cli/2.1.22\x7f"} {
		require.False(t, IsAcceptableFingerprintUserAgent(raw))
		cache := &stubIdentityCache{}
		fp, err := NewRequestFingerprint(cache).GetOrCreateFingerprint(t.Context(), 11, http.Header{"User-Agent": {raw}})
		require.NoError(t, err)
		require.Equal(t, DefaultFingerprint.UserAgent, fp.UserAgent)
		require.Equal(t, DefaultFingerprint.UserAgent, cache.lastSet.UserAgent)
	}
	const caller = "claude-cli/2.9.0 (external, claude-vscode)"
	require.True(t, IsAcceptableFingerprintUserAgent(caller))
	cache := &stubIdentityCache{}
	fp, err := NewRequestFingerprint(cache).GetOrCreateFingerprint(t.Context(), 11, http.Header{"User-Agent": {caller}})
	require.NoError(t, err)
	require.Equal(t, caller, fp.UserAgent)
}

func TestPikewayFingerprintRepairDoesNotMutateBorrowedCache(t *testing.T) {
	for _, cached := range []*Fingerprint{
		{ClientID: "retained", UserAgent: "malformed"},
		{ClientID: "retained", UserAgent: "claude-cli/2.1.22 (external, cli)", UpdatedAt: time.Now().Add(-48 * time.Hour).Unix()},
	} {
		before := *cached
		cache := &pikewayBorrowedFingerprintCache{borrowed: cached}
		fp, err := NewRequestFingerprint(cache).GetOrCreateFingerprint(t.Context(), 11, nil)
		// Failed refreshes now report cache failure so builders skip identity
		// rewriting; the borrowed snapshot must still remain untouched.
		var cacheErr *FingerprintCacheError
		require.ErrorAs(t, err, &cacheErr)
		require.Equal(t, "refresh", cacheErr.Operation)
		require.Nil(t, fp)
		require.Equal(t, before, *cache.borrowed, "a failed persistence must leave cache-owned memory unchanged")
	}
}
