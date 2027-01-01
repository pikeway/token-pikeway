package rediscache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
)

// pikeway_fingerprint_test.go exercises Redis atomic publication and conditional
// renewal, corrupt cache handling, expiry, cancellation, and ambiguous writes.

type pikewayFingerprintRedisHook struct {
	failSetNX bool
	failGet   bool
	loseAck   bool
	err       error
}

func (h *pikewayFingerprintRedisHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

func (h *pikewayFingerprintRedisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h *pikewayFingerprintRedisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if h.failGet && cmd.Name() == "get" {
			return h.err
		}
		isNX := cmd.Name() == "set" && fmt.Sprint(cmd.Args()[len(cmd.Args())-1]) == "nx"
		if h.failSetNX && isNX {
			return h.err
		}
		if err := next(ctx, cmd); err != nil {
			return err
		}
		if h.loseAck && isNX {
			return h.err
		}
		return nil
	}
}

func TestPikewayFingerprintRedisAtomicInitialization(t *testing.T) {
	server := miniredis.RunT(t)
	const count = 32
	winners := make([]*anthropic.Fingerprint, count)
	errs := make([]error, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range count {
		// Separate clients/stores bypass process-local service coordination.
		client := redis.NewClient(&redis.Options{Addr: server.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		store := NewFingerprintStore(client).(*FingerprintStore)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			winners[i], errs[i] = store.InitializeFingerprint(t.Context(), 4101, &anthropic.Fingerprint{
				ClientID: fmt.Sprintf("candidate-%d", i), UserAgent: "test-sdk/1.2.3", UpdatedAt: time.Now().Unix(),
			})
		}()
	}
	close(start)
	wg.Wait()
	for i := range count {
		require.NoError(t, errs[i])
		require.Equal(t, winners[0].ClientID, winners[i].ClientID)
	}
	var stored anthropic.Fingerprint
	data, err := server.Get(fingerprintKey(4101))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(data), &stored))
	require.Equal(t, winners[0].ClientID, stored.ClientID)
	require.Equal(t, FingerprintTTL, server.TTL(fingerprintKey(4101)))
}

func TestPikewayFingerprintRedisMissingAndCorrupt(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()
	store := NewFingerprintStore(client).(*FingerprintStore)
	fp, err := store.GetFingerprint(t.Context(), 4102)
	require.Nil(t, fp)
	require.ErrorIs(t, err, redis.Nil)
	require.ErrorIs(t, err, anthropic.ErrFingerprintMissing)

	for _, raw := range []string{"broken-json", "null", "{}", `{"ClientID":""}`, `{"ClientID":12}`, `{"ClientID":"   "}`} {
		t.Run(raw, func(t *testing.T) {
			require.NoError(t, server.Set(fingerprintKey(4102), raw))
			fp, err := anthropic.NewRequestFingerprint(store).GetOrCreateFingerprint(t.Context(), 4102, nil)
			require.Nil(t, fp)
			require.Error(t, err)
			require.NotErrorIs(t, err, anthropic.ErrFingerprintMissing)
			got, getErr := server.Get(fingerprintKey(4102))
			require.NoError(t, getErr)
			require.Equal(t, raw, got, "present invalid data must not be reinitialized")
		})
	}
}

func TestPikewayFingerprintRedisRefreshPreservesIdentity(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()
	store := NewFingerprintStore(client).(*FingerprintStore)
	original := &anthropic.Fingerprint{ClientID: "winner", UserAgent: "test-sdk/1.2.3"}
	_, err := store.InitializeFingerprint(t.Context(), 4103, original)
	require.NoError(t, err)
	server.FastForward(24 * time.Hour)
	updated := *original
	updated.UserAgent = "test-sdk/1.2.4"
	require.NoError(t, store.RefreshFingerprint(t.Context(), 4103, &updated))
	require.Equal(t, FingerprintTTL, server.TTL(fingerprintKey(4103)))
	got, err := store.GetFingerprint(t.Context(), 4103)
	require.NoError(t, err)
	require.Equal(t, updated, *got)

	replacement := &anthropic.Fingerprint{ClientID: "other-winner", UserAgent: "test-sdk/1.2.5"}
	val, err := json.Marshal(replacement)
	require.NoError(t, err)
	require.NoError(t, server.Set(fingerprintKey(4103), string(val)))
	require.ErrorIs(t, store.RefreshFingerprint(t.Context(), 4103, &updated), anthropic.ErrFingerprintIdentityConflict)
	got, err = store.GetFingerprint(t.Context(), 4103)
	require.NoError(t, err)
	require.Equal(t, replacement.ClientID, got.ClientID)

	server.Del(fingerprintKey(4103))
	require.ErrorIs(t, store.RefreshFingerprint(t.Context(), 4103, &updated), anthropic.ErrFingerprintMissing)
	require.False(t, server.Exists(fingerprintKey(4103)), "stale renewal cannot resurrect expired identity")
	for _, raw := range []string{"broken-json", "null", "{}", `{"ClientID":12}`} {
		require.NoError(t, server.Set(fingerprintKey(4103), raw))
		require.ErrorIs(t, store.RefreshFingerprint(t.Context(), 4103, &updated), anthropic.ErrFingerprintInvalid)
		got, err := server.Get(fingerprintKey(4103))
		require.NoError(t, err)
		require.Equal(t, raw, got)
	}
}

func TestPikewayFingerprintRedisFailuresNeverReturnCandidate(t *testing.T) {
	for _, mode := range []string{"read outage", "NX outage", "lost acknowledgement", "winner read outage"} {
		t.Run(mode, func(t *testing.T) {
			server := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
			defer func() { _ = client.Close() }()
			store := NewFingerprintStore(client).(*FingerprintStore)
			failure := errors.New("simulated cache outage")
			hook := &pikewayFingerprintRedisHook{err: failure}
			client.AddHook(hook)
			switch mode {
			case "read outage":
				hook.failGet = true
			case "NX outage":
				hook.failSetNX = true
			case "lost acknowledgement":
				hook.loseAck = true
			case "winner read outage":
				_, err := store.InitializeFingerprint(t.Context(), 4104, &anthropic.Fingerprint{ClientID: "winner", UserAgent: "test-sdk/1.2.3"})
				require.NoError(t, err)
				hook.failGet = true
			}
			var fp *anthropic.Fingerprint
			var err error
			if mode == "winner read outage" {
				fp, err = store.InitializeFingerprint(t.Context(), 4104, &anthropic.Fingerprint{ClientID: "loser"})
			} else {
				fp, err = anthropic.NewRequestFingerprint(store).GetOrCreateFingerprint(t.Context(), 4104, nil)
			}
			require.Nil(t, fp)
			require.ErrorIs(t, err, failure)
			if mode == "lost acknowledgement" {
				require.True(t, server.Exists(fingerprintKey(4104)), "write succeeded despite missing acknowledgement")
			} else if mode != "winner read outage" {
				require.False(t, server.Exists(fingerprintKey(4104)))
			}
		})
	}
}

func TestPikewayFingerprintRedisExpiryAndCancellation(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()
	store := NewFingerprintStore(client).(*FingerprintStore)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fp, err := store.InitializeFingerprint(ctx, 4105, &anthropic.Fingerprint{ClientID: "cancelled"})
	require.Nil(t, fp)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, server.Exists(fingerprintKey(4105)))

	service := anthropic.NewRequestFingerprint(store)
	first, err := service.GetOrCreateFingerprint(t.Context(), 4105, nil)
	require.NoError(t, err)
	server.FastForward(FingerprintTTL + time.Second)
	second, err := service.GetOrCreateFingerprint(t.Context(), 4105, nil)
	require.NoError(t, err)
	require.NotEqual(t, first.ClientID, second.ClientID, "TTL expiry remains expiry, not permanent storage")
}
