package promotion

import (
	"context"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/TokenFlux/TokenRouter/internal/idempotency"
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_affiliate_withdraw.go validates offline withdrawal registrations.
// This operation only consumes affiliate quota and records an existing payout.

type PikewayAffiliateRecordKind struct {
	Action string `json:"action"`
}

type PikewayAffiliateWithdrawal struct {
	LedgerID            int64     `json:"ledger_id"`
	UserID              int64     `json:"user_id"`
	ActorID             int64     `json:"actor_id"`
	Action              string    `json:"action"`
	Amount              string    `json:"amount"`
	AvailableQuotaAfter string    `json:"available_quota_after"`
	FrozenQuotaAfter    string    `json:"frozen_quota_after"`
	HistoryQuotaAfter   string    `json:"history_quota_after"`
	CreatedAt           time.Time `json:"created_at"`
}

type PikewayAffiliateWithdrawalRepository interface {
	PikewayWithdraw(context.Context, int64, int64, string, string) (*PikewayAffiliateWithdrawal, bool, error)
}

// PikewayWithdrawalIdentity validates a required header and namespaces it by
// administrator and operation, deliberately excluding the target and payload.
func PikewayWithdrawalIdentity(actorID int64, key string) (string, error) {
	normalized, err := idempotency.NormalizeIdempotencyKey(key)
	if err != nil {
		return "", err
	}
	if normalized == "" {
		return "", apperror.BadRequest("IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key is required")
	}
	if actorID <= 0 {
		return "", apperror.Unauthorized("UNAUTHORIZED", "administrator identity required")
	}
	return idempotency.BuildIdempotencyKeyHash("pikeway.affiliate.withdraw", strconv.FormatInt(actorID, 10), "POST", "/api/v1/admin/affiliates/users/:user_id/withdraw", normalized), nil
}

// PikewayNormalizeWithdrawalAmount uses decimal rounding before checking the
// numeric(20,8) range; exponent and oversized representations are rejected.
func PikewayNormalizeWithdrawalAmount(raw string) (string, error) {
	if len(raw) == 0 || len(raw) > 40 {
		return "", apperror.BadRequest("INVALID_AMOUNT", "invalid withdrawal amount")
	}
	for _, c := range raw {
		if (c < '0' || c > '9') && c != '.' {
			return "", apperror.BadRequest("INVALID_AMOUNT", "invalid withdrawal amount")
		}
	}
	amount, err := decimal.NewFromString(raw)
	if err != nil {
		return "", apperror.BadRequest("INVALID_AMOUNT", "invalid withdrawal amount")
	}
	amount = amount.Round(8)
	if !amount.IsPositive() || amount.GreaterThanOrEqual(decimal.New(1, 12)) {
		return "", apperror.BadRequest("INVALID_AMOUNT", "withdrawal amount must be positive and below one trillion")
	}
	return amount.StringFixed(8), nil
}

// PikewayRegisterOfflineWithdrawal only calls the repository after validating
// amount and identity. Storage owns replay, thaw, deduction and ledger commit.
// @project-doc docs/domains/promotions_and_affiliates.md#offline_withdrawals
func (s *AffiliateService) PikewayRegisterOfflineWithdrawal(ctx context.Context, actorID, userID int64, amount, key string) (*PikewayAffiliateWithdrawal, bool, error) {
	identity, err := PikewayWithdrawalIdentity(actorID, key)
	if err != nil {
		return nil, false, err
	}
	amount, err = PikewayNormalizeWithdrawalAmount(amount)
	if err != nil {
		return nil, false, err
	}
	if userID <= 0 {
		return nil, false, apperror.BadRequest("INVALID_USER", "invalid user")
	}
	if s == nil {
		return nil, false, apperror.ServiceUnavailable("SERVICE_UNAVAILABLE", "affiliate service unavailable")
	}
	repo, ok := s.repo.(PikewayAffiliateWithdrawalRepository)
	if !ok {
		return nil, false, apperror.ServiceUnavailable("SERVICE_UNAVAILABLE", "affiliate withdrawal unavailable")
	}
	return repo.PikewayWithdraw(ctx, actorID, userID, amount, identity)
}
