package rediscache

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/identity"
)

// resetSender keeps the last reset link handed to the notification module.
type resetSender struct {
	identity.EmailChallengeSender
	link string
}

func (s *resetSender) SendPasswordResetMessage(_ context.Context, _, _, link, _ string) error {
	s.link = link
	return nil
}

func newChallenges(t *testing.T) (*identity.EmailChallenges, identity.EmailCache, *resetSender, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache, sender := NewEmailCache(client), &resetSender{}
	return identity.NewEmailChallenges(cache, sender), cache, sender, server
}

// countParallel runs fn n times at once and returns the results grouped by error.
func countParallel(n int, fn func() error) (ok int, failed map[error]int) {
	failed = map[error]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			err := fn()
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else {
				failed[err]++
			}
		})
	}
	wg.Wait()
	return ok, failed
}

// TestParallelWrongCodesShareOneAllowance sends many wrong guesses at once. Only
// the allowance minus one get the plain invalid answer, and the right code is
// refused afterwards.
func TestParallelWrongCodesShareOneAllowance(t *testing.T) {
	challenges, cache, _, server := newChallenges(t)
	ctx, email := context.Background(), "user@example.com"
	require.NoError(t, cache.SetVerificationCode(ctx, email, &identity.VerificationCodeData{Code: "123456"}, time.Minute))

	_, failed := countParallel(40, func() error { return challenges.VerifyCode(ctx, email, "000000") })
	require.Equal(t, identity.MaxVerifyCodeAttempts-1, failed[identity.ErrInvalidVerifyCode])
	require.ErrorIs(t, challenges.VerifyCode(ctx, email, "123456"), identity.ErrVerifyCodeMaxAttempts)

	// A new code starts a new allowance, and its last attempt may still succeed.
	require.NoError(t, cache.SetVerificationCode(ctx, email, &identity.VerificationCodeData{Code: "654321"}, time.Minute))
	for range identity.MaxVerifyCodeAttempts - 1 {
		require.ErrorIs(t, challenges.VerifyCode(ctx, email, "000000"), identity.ErrInvalidVerifyCode)
	}
	require.NoError(t, challenges.VerifyCode(ctx, email, "654321"))
	require.Empty(t, server.Keys())
}

// TestNotifyCodeAttemptsAreCounted checks the counter of the separate
// notification-address namespace, including its expiry with the code.
func TestNotifyCodeAttemptsAreCounted(t *testing.T) {
	_, cache, _, server := newChallenges(t)
	ctx, email := context.Background(), "user@example.com"
	_, err := cache.ReserveNotifyVerifyAttempt(ctx, email)
	require.ErrorIs(t, err, redis.Nil)

	require.NoError(t, cache.SetNotifyVerifyCode(ctx, email, &identity.VerificationCodeData{Code: "123456"}, time.Minute))
	attempts, err := cache.ReserveNotifyVerifyAttempt(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 1, attempts)
	data, err := cache.GetNotifyVerifyCode(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 1, data.Attempts)
	server.FastForward(time.Minute)
	require.Empty(t, server.Keys())
}

// TestPasswordResetTokenIsHashedAndUsedOnce checks that the link's token is not
// stored and that parallel requests cannot both consume it.
func TestPasswordResetTokenIsHashedAndUsedOnce(t *testing.T) {
	challenges, _, sender, server := newChallenges(t)
	ctx, email := context.Background(), "user@example.com"
	require.NoError(t, challenges.SendPasswordResetEmail(ctx, email, "site", "https://example.com/reset"))
	_, token, found := strings.Cut(sender.link, "&token=")
	require.True(t, found)
	stored, err := server.Get(passwordResetKey(email))
	require.NoError(t, err)
	require.NotContains(t, stored, token)

	require.ErrorIs(t, challenges.ConsumePasswordResetToken(ctx, email, "wrong"), identity.ErrInvalidResetToken)
	ok, _ := countParallel(20, func() error { return challenges.ConsumePasswordResetToken(ctx, email, token) })
	require.Equal(t, 1, ok)
}

// TestVerifyCodeKey covers empty and punctuated mailbox inputs used as challenge
// keys. The returned key retains plus tags, dots, and subdomains after adding the
// verification prefix for each supplied address.
func TestVerifyCodeKey(t *testing.T) {
	tests := []struct {
		name     string // named key construction case
		email    string // supplied mailbox input text
		expected string // expected Redis key text
	}{
		{
			name:     "normal_email",
			email:    "user@example.com",
			expected: "verify_code:user@example.com",
		},
		{
			name:     "empty_email",
			email:    "",
			expected: "verify_code:",
		},
		{
			name:     "email_with_plus",
			email:    "user+tag@example.com",
			expected: "verify_code:user+tag@example.com",
		},
		{
			name:     "email_with_special_chars",
			email:    "user.name+tag@sub.domain.com",
			expected: "verify_code:user.name+tag@sub.domain.com",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := verifyCodeKey(tc.email)
			require.Equal(t, tc.expected, got)
		})
	}
}
