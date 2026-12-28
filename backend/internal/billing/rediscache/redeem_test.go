package rediscache

import (
	"math"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// TestRedeemRateLimitKey formats positive, zero, negative and maximum int64
// user IDs. It checks the exact attempt-counter namespace and decimal identity
// for each supplied case.
func TestRedeemRateLimitKey(t *testing.T) {
	tests := []struct {
		name     string // test case display name
		userID   int64  // supplied user key identifier
		expected string // expected complete Redis key
	}{
		{
			name:     "normal_user_id",
			userID:   123,
			expected: "redeem:ratelimit:v2:123",
		},
		{
			name:     "zero_user_id",
			userID:   0,
			expected: "redeem:ratelimit:v2:0",
		},
		{
			name:     "negative_user_id",
			userID:   -1,
			expected: "redeem:ratelimit:v2:-1",
		},
		{
			name:     "max_int64",
			userID:   math.MaxInt64,
			expected: "redeem:ratelimit:v2:9223372036854775807",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := redeemRateLimitKey(tc.userID)
			require.Equal(t, tc.expected, got)
		})
	}
}

// TestRedeemLockKey formats ordinary, empty and punctuation-bearing code text.
// It checks the lock prefix is followed by that exact supplied text without
// code normalization.
func TestRedeemLockKey(t *testing.T) {
	tests := []struct {
		name     string // test case display name
		code     string // supplied exact code text
		expected string // expected complete Redis key
	}{
		{
			name:     "normal_code",
			code:     "ABC123",
			expected: "redeem:lock:ABC123",
		},
		{
			name:     "empty_code",
			code:     "",
			expected: "redeem:lock:",
		},
		{
			name:     "code_with_special_chars",
			code:     "CODE-2024:test",
			expected: "redeem:lock:CODE-2024:test",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := redeemLockKey(tc.code)
			require.Equal(t, tc.expected, got)
		})
	}
}

// TestRedeemAttemptWindowIsFixed records failures over most of one window. The
// later failure must not extend it, so the user is admitted again when the
// window of the first failure ends.
func TestRedeemAttemptWindowIsFixed(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewRedeemCache(client)

	require.NoError(t, cache.IncrementRedeemAttemptCount(t.Context(), 7))
	server.FastForward(redeemRateLimitWindow - time.Minute)
	require.NoError(t, cache.IncrementRedeemAttemptCount(t.Context(), 7))
	count, err := cache.GetRedeemAttemptCount(t.Context(), 7)
	require.NoError(t, err)
	require.Equal(t, 2, count)

	server.FastForward(time.Minute)
	count, err = cache.GetRedeemAttemptCount(t.Context(), 7)
	require.NoError(t, err)
	require.Zero(t, count)
}
