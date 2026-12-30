package postgres

import (
	"context"
	"fmt"

	dbent "github.com/TokenFlux/TokenRouter/ent"
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/promotion"
)

// pikeway_affiliate_withdraw.go commits offline payout receipts and exact quota
// deductions together. The unique operation claim serializes identical retries.

func (r *affiliateRepository) PikewayWithdraw(ctx context.Context, actorID, userID int64, amount, operationID string) (*promotion.PikewayAffiliateWithdrawal, bool, error) {
	var receipt *promotion.PikewayAffiliateWithdrawal
	var replay bool
	err := r.withTx(ctx, func(txCtx context.Context, client *dbent.Client) error {
		res, err := client.ExecContext(txCtx, `INSERT INTO user_affiliate_ledger(user_id,action,amount,operation_id,pikeway_actor_id,created_at,updated_at)
SELECT id,'withdraw',$2::numeric,$3,$4,NOW(),NOW() FROM users WHERE id=$1 AND deleted_at IS NULL
ON CONFLICT (operation_id) WHERE operation_id IS NOT NULL DO NOTHING`, userID, amount, operationID, actorID)
		if err != nil {
			return err
		}
		inserted, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if inserted == 0 {
			receipt, err = pikewayReadWithdrawal(txCtx, client, operationID)
			if err != nil {
				return err
			}
			if receipt.UserID != userID || receipt.Amount != amount || receipt.ActorID != actorID {
				return apperror.Conflict("IDEMPOTENCY_KEY_CONFLICT", "idempotency key already used with a different withdrawal")
			}
			replay = true
			return nil
		}
		// Use the same thaw-before-profile ordering as the existing transfer path.
		// Insufficient funds rolls back the claim and thaw as well as deduction.
		if _, err = client.ExecContext(txCtx, `WITH matured AS (
UPDATE user_affiliate_ledger SET frozen_until=NULL,updated_at=NOW()
WHERE user_id=$1 AND action='accrue' AND frozen_until IS NOT NULL AND frozen_until<=NOW() RETURNING amount
), total AS (SELECT COALESCE(SUM(amount),0) AS amount FROM matured)
UPDATE user_affiliates a SET aff_quota=a.aff_quota+t.amount,
aff_frozen_quota=GREATEST(a.aff_frozen_quota-t.amount,0),updated_at=NOW()
FROM total t WHERE a.user_id=$1 AND t.amount>0`, userID); err != nil {
			return err
		}
		res, err = client.ExecContext(txCtx, `UPDATE user_affiliates SET aff_quota=aff_quota-$2::numeric,updated_at=NOW() WHERE user_id=$1 AND aff_quota >= $2::numeric`, userID, amount)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return apperror.BadRequest("AFFILIATE_QUOTA_INSUFFICIENT", "insufficient available affiliate quota")
		}
		_, err = client.ExecContext(txCtx, `UPDATE user_affiliate_ledger l SET aff_quota_after=a.aff_quota,aff_frozen_quota_after=a.aff_frozen_quota,aff_history_quota_after=a.aff_history_quota,updated_at=NOW() FROM user_affiliates a WHERE l.operation_id=$1 AND a.user_id=l.user_id`, operationID)
		if err != nil {
			return err
		}
		receipt, err = pikewayReadWithdrawal(txCtx, client, operationID)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return receipt, replay, nil
}

func pikewayReadWithdrawal(ctx context.Context, client affiliateQueryExecer, operationID string) (*promotion.PikewayAffiliateWithdrawal, error) {
	rows, err := client.QueryContext(ctx, `SELECT id,user_id,pikeway_actor_id,action,amount::text,aff_quota_after::text,aff_frozen_quota_after::text,aff_history_quota_after::text,created_at FROM user_affiliate_ledger WHERE operation_id=$1`, operationID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, apperror.NotFound("USER_NOT_FOUND", "user not found")
	}
	var receipt promotion.PikewayAffiliateWithdrawal
	if err := rows.Scan(&receipt.LedgerID, &receipt.UserID, &receipt.ActorID, &receipt.Action, &receipt.Amount, &receipt.AvailableQuotaAfter, &receipt.FrozenQuotaAfter, &receipt.HistoryQuotaAfter, &receipt.CreatedAt); err != nil {
		return nil, fmt.Errorf("read withdrawal receipt: %w", err)
	}
	return &receipt, rows.Err()
}
