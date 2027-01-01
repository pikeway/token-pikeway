//go:build integration

package rediscache

import (
	"fmt"
	"sync"

	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
)

// pikeway_fingerprint_integration_test.go extends IdentityCacheSuite with actual
// Redis SET NX contention and Lua refresh checks, independent of service locks.

func (s *IdentityCacheSuite) TestPikewayAtomicInitialization() {
	const count = 32
	winners := make([]*anthropic.Fingerprint, count)
	errs := make([]error, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range count {
		store := NewFingerprintStore(s.RDB).(*FingerprintStore)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			winners[i], errs[i] = store.InitializeFingerprint(s.Ctx, 5101, &anthropic.Fingerprint{
				ClientID: fmt.Sprintf("candidate-%d", i), UserAgent: "test-sdk/1.2.3",
			})
		}()
	}
	close(start)
	wg.Wait()
	for i := range count {
		s.Require().NoError(errs[i])
		s.Require().Equal(winners[0].ClientID, winners[i].ClientID)
	}
	stored, err := s.cache.GetFingerprint(s.Ctx, 5101)
	s.Require().NoError(err)
	s.Require().Equal(winners[0].ClientID, stored.ClientID)
}

func (s *IdentityCacheSuite) TestPikewayConditionalRefresh() {
	fp := &anthropic.Fingerprint{ClientID: "winner", UserAgent: "test-sdk/1.2.3"}
	_, err := s.cache.InitializeFingerprint(s.Ctx, 5102, fp)
	s.Require().NoError(err)
	fp.UserAgent = "test-sdk/1.2.4"
	s.Require().NoError(s.cache.RefreshFingerprint(s.Ctx, 5102, fp))
	stored, err := s.cache.GetFingerprint(s.Ctx, 5102)
	s.Require().NoError(err)
	s.Require().Equal(*fp, *stored)

	stale := *fp
	stale.ClientID = "other"
	s.Require().ErrorIs(s.cache.RefreshFingerprint(s.Ctx, 5102, &stale), anthropic.ErrFingerprintIdentityConflict)
	s.Require().NoError(s.RDB.Del(s.Ctx, fingerprintKey(5102)).Err())
	s.Require().ErrorIs(s.cache.RefreshFingerprint(s.Ctx, 5102, fp), anthropic.ErrFingerprintMissing)
	s.Require().EqualValues(0, s.RDB.Exists(s.Ctx, fingerprintKey(5102)).Val())
}
