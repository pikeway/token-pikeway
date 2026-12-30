package billing

import (
	"context"
	"encoding/json"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_subscription_bulk.go applies confirmed subscription actions with durable
// per-item receipts. Each item commits independently, including chain changes.

type PikewaySubscriptionBulkInput struct {
	SubscriptionIDs []int64 `json:"subscription_ids" binding:"required,min=1,max=100,dive,gt=0"`
	Action          string  `json:"action" binding:"required,oneof=extend reset_quota revoke restore"`
	Days            int     `json:"days,omitempty"`
	Daily           bool    `json:"daily,omitempty"`
	Weekly          bool    `json:"weekly,omitempty"`
	Monthly         bool    `json:"monthly,omitempty"`
	Confirm         bool    `json:"confirm" binding:"required"`
}

type PikewaySubscriptionActionItem struct {
	SubscriptionID int64  `json:"subscription_id"`
	Success        bool   `json:"success"`
	Reason         string `json:"reason,omitempty"`
	Error          string `json:"error,omitempty"`
}

type PikewaySubscriptionBulkResult struct {
	SuccessCount int                             `json:"success_count"`
	FailedCount  int                             `json:"failed_count"`
	Results      []PikewaySubscriptionActionItem `json:"results"`
}

// PikewaySubscriptionBulkTransactions commits a receipt with each mutation.
// A replay returns its saved receipt without calling mutate again.
type PikewaySubscriptionBulkTransactions interface {
	PikewayBulkItem(context.Context, string, string, int64, func(context.Context) error) (PikewaySubscriptionActionItem, bool, error)
}

func (input *PikewaySubscriptionBulkInput) Validate() error {
	if input == nil || !input.Confirm {
		return apperror.BadRequest("CONFIRMATION_REQUIRED", "explicit confirmation is required")
	}
	if len(input.SubscriptionIDs) == 0 || len(input.SubscriptionIDs) > 100 {
		return apperror.BadRequest("INVALID_BULK_SUBSCRIPTIONS", "subscription_ids must contain between 1 and 100 IDs")
	}
	for _, id := range input.SubscriptionIDs {
		if id <= 0 {
			return apperror.BadRequest("INVALID_SUBSCRIPTION_ID", "subscription IDs must be positive")
		}
	}
	switch input.Action {
	case "extend":
		if input.Days == 0 || input.Days < -MaxValidityDays || input.Days > MaxValidityDays {
			return apperror.BadRequest("INVALID_ADJUSTMENT_DAYS", "days must be nonzero and between -36500 and 36500")
		}
	case "reset_quota":
		if !input.Daily && !input.Weekly && !input.Monthly {
			return ErrInvalidInput
		}
	case "revoke", "restore":
	default:
		return apperror.BadRequest("INVALID_SUBSCRIPTION_ACTION", "invalid subscription action")
	}
	return nil
}

// PikewayBulkSubscriptionAction preserves first occurrence order and delegates
// grant rules to the existing locked lifecycle services. Extending adds signed
// days; a reset touches only the selected windows. A saved failure is stable:
// retrying failed items intentionally requires a new command identity.
// @project-doc docs/domains/payments_and_entitlements.md#subscription_bulk_actions
func (s *SubscriptionService) PikewayBulkSubscriptionAction(ctx context.Context, operationID string, input *PikewaySubscriptionBulkInput) (*PikewaySubscriptionBulkResult, bool, error) {
	if err := input.Validate(); err != nil {
		return nil, false, err
	}
	store, ok := s.transactions.(PikewaySubscriptionBulkTransactions)
	if !ok || operationID == "" {
		return nil, false, apperror.ServiceUnavailable("BULK_ACTION_UNAVAILABLE", "durable subscription operations unavailable")
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, false, err
	}
	result := &PikewaySubscriptionBulkResult{Results: make([]PikewaySubscriptionActionItem, 0, len(input.SubscriptionIDs))}
	seen := make(map[int64]bool, len(input.SubscriptionIDs))
	replayed := true
	for _, id := range input.SubscriptionIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		item, replay, err := store.PikewayBulkItem(ctx, operationID, string(payload), id, func(txCtx context.Context) error {
			if input.Action != "restore" {
				// Validate refund holds for resets as well as expiry/revoke writes.
				if err := s.transactions.LockSubscription(txCtx, id); err != nil {
					return err
				}
				sub, err := s.userSubRepo.GetByID(txCtx, id)
				if err != nil {
					return err
				}
				if sub.RefundHoldOperationID != nil {
					return ErrSubscriptionRefundHeld
				}
			}
			switch input.Action {
			case "extend":
				_, err := s.ExtendSubscription(txCtx, id, input.Days)
				return err
			case "reset_quota":
				_, err := s.AdminResetQuota(txCtx, id, input.Daily, input.Weekly, input.Monthly)
				return err
			case "revoke":
				return s.RevokeSubscription(txCtx, id)
			default:
				_, err := s.RestoreSubscription(txCtx, id)
				return err
			}
		})
		if err != nil {
			return nil, false, err
		}
		replayed = replayed && replay
		result.Results = append(result.Results, item)
		if item.Success {
			result.SuccessCount++
		} else {
			result.FailedCount++
		}
	}
	return result, replayed, nil
}
