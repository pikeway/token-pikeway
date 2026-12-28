package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math/big"
	"net/url"
	"time"
)

// email_challenges.go issues, sends, verifies, and consumes email challenge
// credentials.
// Email verification and password reset each save credentials before requesting
// a notification send. A failed send leaves the saved credential available
// under its cache lifetime, and every reset send issues a new token. Recent
// verification records enforce their own send cooldown; reset
// cooldown markers are written separately after the reset sender reports
// success.
//
// Verification reserves an attempt atomically before comparing a code, so parallel
// guesses share one allowance. Reset tokens are stored as SHA-256 hashes and
// consumed by an atomic compare-and-delete, so each is accepted once.

// EmailChallengeSender requests notification delivery after identity prepares
// its credentials.
type EmailChallengeSender interface {
	// SendVerifyCodeMessage sends the prepared challenge using email, site name
	// and locale text. The caller has already saved the credential; a send error
	// is returned and leaves credential cleanup with identity.
	SendVerifyCodeMessage(context.Context, string, string, string, string) error
	// SendPasswordResetMessage sends the prepared reset link to the account email.
	// Identity has already saved or reused its token; the sender returns its
	// delivery result for the caller's cooldown and failure handling.
	SendPasswordResetMessage(context.Context, string, string, string, string) error
}

// EmailChallenges prepares, verifies and cleans up email credentials around
// notification sends.
// @project-doc docs/domains/identity_and_tenancy.md#email_challenges
type EmailChallenges struct {
	cache  EmailCache           // challenge and cooldown persistence
	sender EmailChallengeSender // prepared notification message sender
}

// NewEmailChallenges retains the cache and sender used by credential
// operations. Configure both before sending messages; credential generation and
// verification use only the dependencies their particular operation needs from
// this instance.
func NewEmailChallenges(cache EmailCache, sender EmailChallengeSender) *EmailChallenges {
	return &EmailChallenges{cache: cache, sender: sender}
}

// GenerateVerifyCode returns a six-character decimal challenge using
// cryptographic random draws.
func (s *EmailChallenges) GenerateVerifyCode() (string, error) {
	// The decimal alphabet permits leading zeros in generated challenges.
	const digits = "0123456789"
	// Keep six positions as text so leading zeros remain part of the generated
	// verification credential delivered to the recipient and compared on
	// submission.
	code := make([]byte, 6)
	for i := range code {
		num, err := rand.Int(rand.Reader, big.NewInt(int64(len(digits))))
		if err != nil {
			return "", err
		}
		code[i] = digits[num.Int64()]
	}
	return string(code), nil
}

// SendVerifyCode saves a new verification credential and requests its email. A
// recently created record returns ErrVerifyCodeTooFrequent, while a cache read
// failure or absent record allows generation to continue. The first optional
// locale is forwarded to the sender after trimming.
//
// Saving precedes the notification request so arriving mail can be checked
// against cached state. Save failures stop delivery, but send failures leave
// the saved credential and its send-cooldown timestamp available. Creation and
// expiry use separate wall-clock reads, and the cache receives VerifyCodeTTL
// for storage.
func (s *EmailChallenges) SendVerifyCode(ctx context.Context, email, siteName string, locale ...string) error {
	// Cooldown uses a usable prior record; a failed lookup does not establish a
	// recent send, so the flow can continue to generating and saving a new
	// challenge.
	existing, err := s.cache.GetVerificationCode(ctx, email)
	if err == nil && existing != nil {
		if time.Since(existing.CreatedAt) < VerifyCodeCooldown {
			return ErrVerifyCodeTooFrequent
		}
	}

	code, err := s.GenerateVerifyCode()
	if err != nil {
		return fmt.Errorf("generate code: %w", err)
	}

	// Save the credential before requesting notification delivery so a recipient
	// can verify mail that arrives quickly; failed delivery keeps this saved code
	// available.
	data := &VerificationCodeData{
		Code:      code,
		Attempts:  0,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(VerifyCodeTTL),
	}
	if err := s.cache.SetVerificationCode(ctx, email, data, VerifyCodeTTL); err != nil {
		return fmt.Errorf("save verify code: %w", err)
	}

	return s.sender.SendVerifyCodeMessage(ctx, email, siteName, code, FirstEmailLocale(locale))
}

// VerifyCode checks the saved challenge and returns the applicable attempt or
// invalid-code error. A match attempts deletion and succeeds even when cleanup
// fails.
func (s *EmailChallenges) VerifyCode(ctx context.Context, email, code string) error {
	if err := verifyCodeWithinLimit(ctx, email, code, s.cache.GetVerificationCode, s.cache.ReserveVerificationAttempt); err != nil {
		return err
	}
	// Cleanup failure leaves deletion unconfirmed but does not reverse the code
	// comparison; diagnose it and let the caller continue its successfully
	// verified operation.
	if err := s.cache.DeleteVerificationCode(ctx, email); err != nil {
		slog.Error("failed to delete verification code after success", "email", email, "error", err)
	}
	return nil
}

// verifyCodeWithinLimit compares code with the saved challenge after reserving
// one attempt. The reservation comes before the comparison, so parallel guesses
// can never test more than MaxVerifyCodeAttempts codes. Missing or unreadable
// records and failed reservations are invalid codes.
func verifyCodeWithinLimit(
	ctx context.Context, email, code string,
	get func(context.Context, string) (*VerificationCodeData, error),
	reserve func(context.Context, string) (int, error),
) error {
	data, err := get(ctx, email)
	if err != nil || data == nil {
		return ErrInvalidVerifyCode
	}
	if data.Attempts >= MaxVerifyCodeAttempts {
		return ErrVerifyCodeMaxAttempts
	}
	attempts, err := reserve(ctx, email)
	if err != nil {
		slog.Error("failed to count verification attempt", "email", email, "error", err)
		return ErrInvalidVerifyCode
	}
	if attempts > MaxVerifyCodeAttempts {
		return ErrVerifyCodeMaxAttempts
	}
	if subtle.ConstantTimeCompare([]byte(data.Code), []byte(code)) == 1 {
		return nil
	}
	if attempts == MaxVerifyCodeAttempts {
		return ErrVerifyCodeMaxAttempts
	}
	return ErrInvalidVerifyCode
}

// GeneratePasswordResetToken returns a random reset credential encoded as
// lowercase hexadecimal.
func (s *EmailChallenges) GeneratePasswordResetToken() (string, error) {
	// Thirty-two random bytes produce sixty-four hexadecimal credential
	// characters.
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// SendPasswordResetEmail issues a new reset token, saves its hash and requests
// the link email. Only the hash is stored, so an earlier link cannot be sent again
// and stops working once a new one is issued.
//
// A send failure leaves the saved credential in place. Callers provide resetURL
// ready for the appended email and token query suffix because this builder does
// not merge existing query parameters. The first optional locale is trimmed and
// forwarded for notification selection.
func (s *EmailChallenges) SendPasswordResetEmail(ctx context.Context, email, siteName, resetURL string, locale ...string) error {
	token, err := s.GeneratePasswordResetToken()
	if err != nil {
		return fmt.Errorf("generate token: %w", err)
	}
	data := &PasswordResetTokenData{
		Token:     hashPasswordResetToken(token),
		CreatedAt: time.Now(),
	}
	if err := s.cache.SetPasswordResetToken(ctx, email, data, PasswordResetTokenTTL); err != nil {
		return fmt.Errorf("save reset token: %w", err)
	}

	// Encode email and token as independent query values so address punctuation
	// and credential text cannot become additional reset-link parameters during
	// transport.
	fullResetURL := fmt.Sprintf("%s?email=%s&token=%s", resetURL, url.QueryEscape(email), url.QueryEscape(token))

	return s.sender.SendPasswordResetMessage(ctx, email, siteName, fullResetURL, FirstEmailLocale(locale))
}

// SendPasswordResetEmailWithCooldown requests reset mail unless a recent-send
// marker is present. A cooldown skip returns nil, and a successful reset sender
// call is followed by a separate cooldown-marker write for queue workers.
//
// Marker-write errors are diagnosed while the completed sender result stays
// successful. The lookup, send and marker operations are separate, so
// overlapping calls can pass the recent-send check before either writes its
// marker. The cache's cooldown read decides how storage failures affect that
// initial check.
func (s *EmailChallenges) SendPasswordResetEmailWithCooldown(ctx context.Context, email, siteName, resetURL string, locale ...string) error {
	if s.cache.IsPasswordResetEmailInCooldown(ctx, email) {
		slog.Info("password reset email skipped due to cooldown", "email", email)
		// A recent-send marker skips notification work but keeps the ordinary
		// successful result, so callers receive no distinct cooldown error from this
		// path.
		return nil
	}

	if err := s.SendPasswordResetEmail(ctx, email, siteName, resetURL, FirstEmailLocale(locale)); err != nil {
		return err
	}

	// Mark the successful sender result afterward; marker failure leaves this
	// recent-send state unconfirmed and is diagnosed while the completed send
	// remains successful.
	if err := s.cache.SetPasswordResetEmailCooldown(ctx, email, PasswordResetEmailCooldown); err != nil {
		slog.Error("failed to set password reset cooldown", "email", email, "error", err)
	}

	return nil
}

// hashPasswordResetToken returns the hexadecimal SHA-256 stored for a reset token.
func hashPasswordResetToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// VerifyPasswordResetToken checks the supplied token against the saved hash
// without consuming it. Missing records, read failures or another token return
// ErrInvalidResetToken.
func (s *EmailChallenges) VerifyPasswordResetToken(ctx context.Context, email, token string) error {
	data, err := s.cache.GetPasswordResetToken(ctx, email)
	if err != nil || data == nil {
		return ErrInvalidResetToken
	}
	if subtle.ConstantTimeCompare([]byte(data.Token), []byte(hashPasswordResetToken(token))) != 1 {
		return ErrInvalidResetToken
	}
	return nil
}

// ConsumePasswordResetToken accepts a reset token once. The cache compares and
// deletes in one step, so parallel requests with the same token cannot both
// succeed; a storage failure rejects the token.
func (s *EmailChallenges) ConsumePasswordResetToken(ctx context.Context, email, token string) error {
	if err := s.VerifyPasswordResetToken(ctx, email, token); err != nil {
		return err
	}
	consumed, err := s.cache.ConsumePasswordResetToken(ctx, email, hashPasswordResetToken(token))
	if err != nil {
		slog.Error("failed to consume password reset token", "email", email, "error", err)
		return ErrInvalidResetToken
	}
	if !consumed {
		return ErrInvalidResetToken
	}
	return nil
}
