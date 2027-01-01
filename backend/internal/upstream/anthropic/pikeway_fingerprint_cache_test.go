package anthropic

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_fingerprint_cache_test.go checks legacy cache coordination, failure
// classification, cancellation, and request continuation without identity rewrite.

type pikewayReliableFingerprintCache struct {
	stubIdentityCache
	readErr    error
	writeErr   error
	reads      int
	entered    chan struct{}
	release    chan struct{}
	writeOnErr bool
}

func (c *pikewayReliableFingerprintCache) GetFingerprint(ctx context.Context, id int64) (*Fingerprint, error) {
	c.reads++
	if c.entered != nil {
		close(c.entered)
		c.entered = nil
		select {
		case <-c.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if c.readErr != nil {
		return nil, c.readErr
	}
	return c.stubIdentityCache.GetFingerprint(ctx, id)
}

func (c *pikewayReliableFingerprintCache) SetFingerprint(ctx context.Context, id int64, fp *Fingerprint) error {
	if c.writeErr != nil && !c.writeOnErr {
		c.setCalls++
		return c.writeErr
	}
	if err := c.stubIdentityCache.SetFingerprint(ctx, id, fp); err != nil {
		return err
	}
	return c.writeErr
}

func TestPikewayFingerprintConcurrentLegacyInitialization(t *testing.T) {
	cache := &pikewayReliableFingerprintCache{}
	const count = 64
	results := make([]*Fingerprint, count)
	errs := make([]error, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			// Distinct services sharing a legacy cache must share coordination.
			results[i], errs[i] = NewRequestFingerprint(cache).GetOrCreateFingerprint(t.Context(), 3101, nil)
		}()
	}
	close(start)
	wg.Wait()
	for i := range count {
		require.NoError(t, errs[i])
		require.NotNil(t, results[i])
		require.Equal(t, results[0].ClientID, results[i].ClientID)
		if i > 0 {
			require.NotSame(t, results[0], results[i])
		}
	}
	require.Equal(t, 1, cache.setCalls)
}

func TestPikewayFingerprintFailuresDoNotSelectReplacement(t *testing.T) {
	outage := errors.New("cache connection unavailable")
	for _, tc := range []struct {
		name   string
		cache  *pikewayReliableFingerprintCache
		cause  error
		writes int
	}{
		{"read outage", &pikewayReliableFingerprintCache{readErr: outage}, outage, 0},
		{"write outage", &pikewayReliableFingerprintCache{writeErr: outage}, outage, 1},
		{"null snapshot", &pikewayReliableFingerprintCache{stubIdentityCache: stubIdentityCache{fingerprint: &Fingerprint{}}}, ErrFingerprintInvalid, 0},
		{"refresh outage", &pikewayReliableFingerprintCache{stubIdentityCache: stubIdentityCache{fingerprint: &Fingerprint{ClientID: "retained", UserAgent: "malformed"}}, writeErr: outage}, outage, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fp, err := NewRequestFingerprint(tc.cache).GetOrCreateFingerprint(t.Context(), 3102, nil)
			require.Nil(t, fp)
			require.ErrorIs(t, err, tc.cause)
			var cacheErr *FingerprintCacheError
			require.ErrorAs(t, err, &cacheErr)
			require.EqualValues(t, 3102, cacheErr.ProviderID)
			require.Equal(t, tc.writes, tc.cache.setCalls)
		})
	}
}

func TestPikewayFingerprintOutageRecoveryRetainsIdentity(t *testing.T) {
	cache := &pikewayReliableFingerprintCache{}
	service := NewRequestFingerprint(cache)
	first, err := service.GetOrCreateFingerprint(t.Context(), 3108, nil)
	require.NoError(t, err)
	cache.readErr = errors.New("temporary cache outage")
	for range 8 {
		fp, err := service.GetOrCreateFingerprint(t.Context(), 3108, nil)
		require.ErrorIs(t, err, cache.readErr)
		require.Nil(t, fp)
	}
	cache.readErr = nil
	recovered, err := service.GetOrCreateFingerprint(t.Context(), 3108, nil)
	require.NoError(t, err)
	require.Equal(t, first.ClientID, recovered.ClientID)
	require.Equal(t, 1, cache.setCalls, "outage did not publish any replacements")
}

func TestPikewayFingerprintExplicitAndLegacyMissing(t *testing.T) {
	for _, missing := range []error{nil, errors.Join(ErrFingerprintMissing, errors.New("adapter miss"))} {
		cache := &pikewayReliableFingerprintCache{readErr: missing}
		fp, err := NewRequestFingerprint(cache).GetOrCreateFingerprint(t.Context(), 3103, nil)
		require.NoError(t, err)
		require.NotEmpty(t, fp.ClientID)
		require.Equal(t, 1, cache.setCalls)
	}
}

func TestPikewayFingerprintAmbiguousWriteRecoversPublishedIdentity(t *testing.T) {
	cache := &pikewayReliableFingerprintCache{writeErr: errors.New("write acknowledgement lost"), writeOnErr: true}
	service := NewRequestFingerprint(cache)
	fp, err := service.GetOrCreateFingerprint(t.Context(), 3104, nil)
	require.Error(t, err)
	require.Nil(t, fp)
	published := cache.fingerprint.ClientID
	cache.writeErr = nil
	fp, err = service.GetOrCreateFingerprint(t.Context(), 3104, nil)
	require.NoError(t, err)
	require.Equal(t, published, fp.ClientID)
	require.Equal(t, 1, cache.setCalls)
}

func TestPikewayFingerprintCoordinationRespectsContextAndProvider(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseHolder := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseHolder()
	cache := &pikewayReliableFingerprintCache{entered: entered, release: release}
	finished := make(chan error, 1)
	go func() {
		_, err := NewRequestFingerprint(cache).GetOrCreateFingerprint(t.Context(), 3105, nil)
		finished <- err
	}()
	<-entered

	// A different provider progresses while the first cache read is blocked.
	other, err := NewRequestFingerprint(&pikewayReliableFingerprintCache{}).GetOrCreateFingerprint(t.Context(), 3106, nil)
	require.NoError(t, err)
	require.NotEmpty(t, other.ClientID)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	fp, err := NewRequestFingerprint(cache).GetOrCreateFingerprint(ctx, 3105, nil)
	require.Nil(t, fp)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Release explicitly before checking the holder; deferred closure covers failures.
	releaseHolder()
	require.NoError(t, <-finished)
	require.Equal(t, 1, cache.reads, "cancelled waiter never enters the cache")

	pikewayFingerprintLocks.Lock()
	_, retained := pikewayFingerprintLocks.entries[3105]
	pikewayFingerprintLocks.Unlock()
	require.False(t, retained, "idle keyed locks must be reclaimed")
}

func TestPikewayFingerprintBuildRequestContinuesOnCacheFailure(t *testing.T) {
	cache := &pikewayReliableFingerprintCache{readErr: errors.New("cache unavailable")}
	originalID := FormatMetadataUserID("original-device", "original-account", "7578cf37-aaca-46e4-a45c-71285d9dbb83", "2.1.78")
	body := []byte(`{"model":"m","messages":[],"metadata":{"user_id":` + strconvQuote(originalID) + `}}`)
	req, prepared, err := BuildRequest(t.Context(), body, "token", "oauth", "m", false, false, RequestOptions{
		ProviderID: 3107, OAuth: true, AccountUUID: "provider-account", MaskSession: true,
		Fingerprint:    NewRequestFingerprint(cache),
		URL:            func() (string, error) { return "https://example.com/v1/messages", nil },
		FastMode:       func(_ context.Context, b []byte, h http.Header) ([]byte, http.Header, error) { return b, h, nil },
		FilterSet:      func(context.Context) map[string]struct{} { return nil },
		BetaOverride:   func() (string, bool) { return "", false },
		ApplyOverrides: func(http.Header) {},
	})
	require.NoError(t, err)
	require.NotNil(t, req)
	require.Contains(t, string(prepared), strconvQuote(originalID))
	require.NotContains(t, string(prepared), "provider-account")
	require.Zero(t, cache.setCalls)
}
