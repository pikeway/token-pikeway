package billing

import (
	"context"
	"fmt"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_redeem_shorten.go is a Pikeway addition: subscription codes with a
// negative day count shorten the recipient's subscription, for refunds.

// ErrRedeemNothingToShorten leaves the code unused.
var ErrRedeemNothingToShorten = apperror.NotFound("REDEEM_SUBSCRIPTION_NOT_FOUND", "no running subscription of this plan to shorten")

// validRedeemValidityDays accepts nil (the plan's own duration), or a day count
// that adds or takes away time.
func validRedeemValidityDays(codeType string, days *int) bool {
	return days == nil || codeType == RedeemTypeSubscription && *days != 0 && *days >= -MaxValidityDays && *days <= MaxValidityDays
}

// ShortenSubscription takes days off the end of the user's timeline of one plan.
// Queued renewals go first; those left without time are revoked. A running
// subscription left without time ends now.
// @project-doc docs/domains/payments_and_entitlements.md#redeem_eligibility
func (s *SubscriptionService) ShortenSubscription(ctx context.Context, userID, planID int64, days int, note string) error {
	return s.withSubscriptionMutationTx(ctx, func(ctx context.Context) error {
		if s.transactions.HasPersistence(ctx) {
			if err := s.transactions.LockGrantUser(ctx, userID); err != nil {
				return err
			}
		}
		chain, err := s.userSubRepo.ListByUserIDAndPlanID(ctx, userID, planID) // oldest first
		if err != nil {
			return err
		}
		now := s.clock.now()
		left := days
		changed := false
		for i := len(chain) - 1; i >= 0 && left > 0; i-- {
			sub := &chain[i]
			if !sub.ExpiresAt.After(now) {
				continue
			}
			if sub.RefundHoldOperationID != nil {
				return ErrSubscriptionRefundHeld
			}
			start := SubscriptionValidityAnchor(sub, now)
			end := sub.ExpiresAt.AddDate(0, 0, -left)
			notes := sub.Notes
			if notes != "" {
				notes += "\n"
			}
			if err := s.userSubRepo.UpdateNotes(ctx, sub.ID, notes+note); err != nil {
				return fmt.Errorf("update subscription notes: %w", err)
			}
			changed = true
			if end.After(start) {
				if err := s.userSubRepo.ExtendExpiry(ctx, sub.ID, end); err != nil {
					return fmt.Errorf("shorten subscription: %w", err)
				}
				break
			}
			// Carry over the days this grant could not cover.
			for left > 0 && sub.ExpiresAt.After(start) {
				sub.ExpiresAt = sub.ExpiresAt.AddDate(0, 0, -1)
				left--
			}
			if start.After(now) {
				err = s.userSubRepo.Delete(ctx, sub.ID)
			} else if err = s.userSubRepo.ExtendExpiry(ctx, sub.ID, now); err == nil {
				err = s.userSubRepo.UpdateStatus(ctx, sub.ID, SubscriptionStatusExpired)
			}
			if err != nil {
				return fmt.Errorf("end subscription: %w", err)
			}
		}
		if !changed {
			return ErrRedeemNothingToShorten
		}
		return nil
	})
}
