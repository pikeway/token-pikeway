package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_alpha_search_test.go verifies independent bounded admission and cleanup
// without acquiring user/provider slots or starting an upstream request.

func TestPikewayAlphaSearchLimiter(t *testing.T) {
	var limiter pikewaySearchLimiter
	release := limiter.acquire(t.Context(), 1, 1, time.Second)
	require.NotNil(t, release)
	other := limiter.acquire(t.Context(), 2, 1, time.Second)
	require.NotNil(t, other)
	other()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Nil(t, limiter.acquire(ctx, 1, 1, time.Second))
	require.Nil(t, limiter.acquire(t.Context(), 1, 1, time.Millisecond))
	release()
	release()
	next := limiter.acquire(t.Context(), 1, 1, time.Second)
	require.NotNil(t, next)
	next()
	require.Empty(t, limiter.users)
}

func TestPikewayAlphaSearchQueueBoundAndRelease(t *testing.T) {
	var limiter pikewaySearchLimiter
	release := limiter.acquire(t.Context(), 1, 1, time.Second)
	limiter.mu.Lock()
	limiter.users[1].waiting = 20
	limiter.mu.Unlock()
	require.Nil(t, limiter.acquire(t.Context(), 1, 1, time.Second))
	limiter.mu.Lock()
	limiter.users[1].waiting = 0
	limiter.mu.Unlock()
	acquired := make(chan func(), 1)
	go func() { acquired <- limiter.acquire(t.Context(), 1, 1, time.Second) }()
	release()
	select {
	case done := <-acquired:
		require.NotNil(t, done)
		done()
	case <-time.After(2 * time.Second):
		t.Fatal("released search slot did not wake its waiter")
	}
}
