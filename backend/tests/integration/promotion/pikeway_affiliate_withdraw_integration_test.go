//go:build integration

package promotion_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/promotion"
	promotionpostgres "github.com/TokenFlux/TokenRouter/internal/promotion/postgres"
)

// pikeway_affiliate_withdraw_integration_test.go exercises exact offline quota
// deduction, replay serialization, concurrent spending and rollback on real PG.

func TestPikewayAffiliateWithdrawalConcurrentReplayAndConflict(t *testing.T) {
	ctx := context.Background()
	client, db := testStore(t)
	user, err := client.User.Create().SetEmail("offline@example.com").SetPasswordHash("hash").SetBalance(3).SetTotalRecharged(7).Save(ctx)
	require.NoError(t, err)
	repo := promotionpostgres.NewAffiliateRepository(client, nil)
	_, err = repo.EnsureUserAffiliate(ctx, user.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE user_affiliates SET aff_quota=1.00000001,aff_frozen_quota=2.00000002,aff_history_quota=3.00000003 WHERE user_id=$1`, user.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO user_affiliate_ledger(user_id,action,amount,frozen_until) VALUES ($1,'accrue',2.00000002,NOW()-interval '1 second')`, user.ID)
	require.NoError(t, err)
	service := promotion.NewAffiliateService(repo, nil, nil, nil, promotion.Runtime{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			receipt, _, e := service.PikewayRegisterOfflineWithdrawal(ctx, 99, user.ID, "1.000000015", "same-key")
			if e != nil {
				t.Error(e)
				return
			}
			if receipt.Amount != "1.00000002" || receipt.AvailableQuotaAfter != "2.00000001" {
				t.Errorf("unexpected receipt: %+v", receipt)
			}
		})
	}
	wg.Wait()
	receipt, replay, err := service.PikewayRegisterOfflineWithdrawal(ctx, 99, user.ID, "1.00000002", "same-key")
	require.NoError(t, err)
	require.True(t, replay)
	require.Equal(t, "2.00000001", receipt.AvailableQuotaAfter)
	_, _, err = service.PikewayRegisterOfflineWithdrawal(ctx, 99, user.ID, "2", "same-key")
	require.Equal(t, "IDEMPOTENCY_KEY_CONFLICT", apperror.Reason(err))
	other, err := client.User.Create().SetEmail("other-offline@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	_, _, err = service.PikewayRegisterOfflineWithdrawal(ctx, 99, other.ID, "1.00000002", "same-key")
	require.Equal(t, "IDEMPOTENCY_KEY_CONFLICT", apperror.Reason(err))
	current, err := client.User.Get(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, 3.0, current.Balance)
	require.Equal(t, 7.0, current.TotalRecharged)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM user_affiliate_ledger WHERE action='withdraw'`).Scan(&count))
	require.Equal(t, 1, count)
	items, total, err := repo.ListAffiliateTransferRecords(ctx, promotion.AffiliateRecordFilter{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "withdraw", items[0].Action)
	require.Nil(t, items[0].BalanceAfter)
}

func TestPikewayAffiliateWithdrawalLedgerFailureRollsBackThawAndQuota(t *testing.T) {
	ctx := context.Background()
	client, db := testStore(t)
	user, err := client.User.Create().SetEmail("offline-rollback@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	repo := promotionpostgres.NewAffiliateRepository(client, nil)
	_, err = repo.EnsureUserAffiliate(ctx, user.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE user_affiliates SET aff_frozen_quota=2,aff_history_quota=2 WHERE user_id=$1`, user.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO user_affiliate_ledger(user_id,action,amount,frozen_until) VALUES ($1,'accrue',2,NOW()-interval '1 second')`, user.ID)
	require.NoError(t, err)
	name := fmt.Sprintf("pikeway_withdraw_failure_%d", user.ID)
	_, err = db.ExecContext(ctx, fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='withdraw' AND NEW.aff_quota_after IS NOT NULL THEN RAISE EXCEPTION 'forced withdrawal snapshot failure'; END IF; RETURN NEW; END; $$`, name))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := db.ExecContext(context.Background(), fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON user_affiliate_ledger; DROP FUNCTION IF EXISTS %s()", name, name))
		require.NoError(t, e)
	})
	_, err = db.ExecContext(ctx, fmt.Sprintf("CREATE TRIGGER %s BEFORE UPDATE ON user_affiliate_ledger FOR EACH ROW EXECUTE FUNCTION %s()", name, name))
	require.NoError(t, err)
	service := promotion.NewAffiliateService(repo, nil, nil, nil, promotion.Runtime{})
	_, _, err = service.PikewayRegisterOfflineWithdrawal(ctx, 99, user.ID, "1", "rollback-key")
	require.ErrorContains(t, err, "forced withdrawal snapshot failure")
	var available, frozen string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT aff_quota::text,aff_frozen_quota::text FROM user_affiliates WHERE user_id=$1`, user.ID).Scan(&available, &frozen))
	require.Equal(t, "0.00000000", available)
	require.Equal(t, "2.00000000", frozen)
	var claimed int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM user_affiliate_ledger WHERE action='withdraw' OR (action='accrue' AND frozen_until IS NULL)`).Scan(&claimed))
	require.Zero(t, claimed)
	_, _, err = service.PikewayRegisterOfflineWithdrawal(ctx, 99, user.ID, "3", "insufficient-key")
	require.Equal(t, "AFFILIATE_QUOTA_INSUFFICIENT", apperror.Reason(err))
}

func TestPikewayAffiliateWithdrawalConcurrentDistinctKeysCannotOverdraw(t *testing.T) {
	ctx := context.Background()
	client, db := testStore(t)
	user, err := client.User.Create().SetEmail("offline-race@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	repo := promotionpostgres.NewAffiliateRepository(client, nil)
	_, err = repo.EnsureUserAffiliate(ctx, user.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE user_affiliates SET aff_quota=1,aff_history_quota=1 WHERE user_id=$1`, user.ID)
	require.NoError(t, err)
	service := promotion.NewAffiliateService(repo, nil, nil, nil, promotion.Runtime{})
	results := make(chan error, 2)
	for _, key := range []string{"first", "second"} {
		go func() {
			_, _, e := service.PikewayRegisterOfflineWithdrawal(ctx, 99, user.ID, "0.75", key)
			results <- e
		}()
	}
	first, second := <-results, <-results
	require.True(t, (first == nil) != (second == nil))
	var quota string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT aff_quota::text FROM user_affiliates WHERE user_id=$1`, user.ID).Scan(&quota))
	require.Equal(t, "0.25000000", quota)
}
