//go:build integration

package billing_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	billingpostgres "github.com/TokenFlux/TokenRouter/internal/billing/postgres"
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_subscription_bulk_integration_test.go verifies independent PG commits,
// chain movement, failure receipts and retry serialization for batch actions.

func TestPikewaySubscriptionBulkPartialReplayAndRenewalChain(t *testing.T) {
	ctx := context.Background()
	client := committedEntitlementClient(t)
	user, err := client.User.Create().SetEmail("bulk-chain@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	plan, err := client.SubscriptionPlan.Create().SetName("bulk chain").SetPrice(1).SetValidityDays(30).Save(ctx)
	require.NoError(t, err)
	repo := billingpostgres.NewUserSubscriptionRepository(client)
	service := billing.NewSubscriptionService(nil, repo, billingpostgres.NewSubscriptionMutations(client))
	first, err := service.AssignSubscription(ctx, &billing.AssignSubscriptionInput{UserID: user.ID, PlanID: plan.ID})
	require.NoError(t, err)
	second, err := service.AssignSubscription(ctx, &billing.AssignSubscriptionInput{UserID: user.ID, PlanID: plan.ID})
	require.NoError(t, err)
	require.Equal(t, billing.SubscriptionStatusPending, second.Status)
	input := &billing.PikewaySubscriptionBulkInput{SubscriptionIDs: []int64{first.ID, 999999999, first.ID}, Action: "extend", Days: 2, Confirm: true}
	key := fmt.Sprintf("chain-%d", time.Now().UnixNano())
	result, replay, err := service.PikewayBulkSubscriptionAction(ctx, key, input)
	require.NoError(t, err)
	require.False(t, replay)
	require.Equal(t, 1, result.SuccessCount)
	require.Equal(t, 1, result.FailedCount)
	require.Len(t, result.Results, 2)
	require.Equal(t, first.ID, result.Results[0].SubscriptionID)
	updated, err := repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, updated.ExpiresAt.Equal(first.ExpiresAt.AddDate(0, 0, 2)))
	queued, err := repo.GetByID(ctx, second.ID)
	require.NoError(t, err)
	require.True(t, queued.StartsAt.Equal(updated.ExpiresAt))
	again, replay, err := service.PikewayBulkSubscriptionAction(ctx, key, input)
	require.NoError(t, err)
	require.True(t, replay)
	require.Equal(t, result, again)
	input.Days = 3
	_, _, err = service.PikewayBulkSubscriptionAction(ctx, key, input)
	require.Equal(t, "IDEMPOTENCY_KEY_CONFLICT", apperror.Reason(err))
	updated, err = repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, updated.ExpiresAt.Equal(first.ExpiresAt.AddDate(0, 0, 2)))

	resetKey := key + "-reset"
	_, err = client.UserSubscription.UpdateOneID(first.ID).SetDailyUsageUsd(3).SetWeeklyUsageUsd(4).Save(ctx)
	require.NoError(t, err)
	reset := &billing.PikewaySubscriptionBulkInput{SubscriptionIDs: []int64{first.ID}, Action: "reset_quota", Daily: true, Confirm: true}
	result, _, err = service.PikewayBulkSubscriptionAction(ctx, resetKey, reset)
	require.NoError(t, err)
	require.Equal(t, 1, result.SuccessCount)
	_, err = client.UserSubscription.UpdateOneID(first.ID).SetDailyUsageUsd(1).Save(ctx)
	require.NoError(t, err)
	_, replay, err = service.PikewayBulkSubscriptionAction(ctx, resetKey, reset)
	require.NoError(t, err)
	require.True(t, replay)
	updated, err = repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, 1.0, updated.DailyUsageUSD)
	require.Equal(t, 4.0, updated.WeeklyUsageUSD)

	// Revoke a queued slot and restore it without disturbing the live grant.
	revoke := &billing.PikewaySubscriptionBulkInput{SubscriptionIDs: []int64{second.ID}, Action: "revoke", Confirm: true}
	result, _, err = service.PikewayBulkSubscriptionAction(ctx, key+"-revoke", revoke)
	require.NoError(t, err)
	require.Equal(t, 1, result.SuccessCount)
	revoke.Action = "restore"
	result, _, err = service.PikewayBulkSubscriptionAction(ctx, key+"-restore", revoke)
	require.NoError(t, err)
	require.Equal(t, 1, result.SuccessCount)
	queued, err = repo.GetByID(ctx, second.ID)
	require.NoError(t, err)
	require.Equal(t, billing.SubscriptionStatusPending, queued.EffectiveStatus(time.Now()))
}

func TestPikewaySubscriptionBulkFailureRollsBackChainAndSavesFailure(t *testing.T) {
	ctx := context.Background()
	client := committedEntitlementClient(t)
	user, err := client.User.Create().SetEmail("bulk-rollback@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	plan, err := client.SubscriptionPlan.Create().SetName("rollback chain").SetPrice(1).SetValidityDays(30).Save(ctx)
	require.NoError(t, err)
	repo := billingpostgres.NewUserSubscriptionRepository(client)
	service := billing.NewSubscriptionService(nil, repo, billingpostgres.NewSubscriptionMutations(client))
	first, err := service.AssignSubscription(ctx, &billing.AssignSubscriptionInput{UserID: user.ID, PlanID: plan.ID})
	require.NoError(t, err)
	second, err := service.AssignSubscription(ctx, &billing.AssignSubscriptionInput{UserID: user.ID, PlanID: plan.ID})
	require.NoError(t, err)
	name := fmt.Sprintf("pikeway_chain_failure_%d", first.ID)
	_, err = integrationDB.ExecContext(ctx, fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.id=%d THEN RAISE EXCEPTION 'forced chain failure'; END IF; RETURN NEW; END; $$`, name, second.ID))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := integrationDB.ExecContext(context.Background(), fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON user_subscriptions; DROP FUNCTION IF EXISTS %s()", name, name))
		require.NoError(t, e)
	})
	_, err = integrationDB.ExecContext(ctx, fmt.Sprintf("CREATE TRIGGER %s BEFORE UPDATE ON user_subscriptions FOR EACH ROW EXECUTE FUNCTION %s()", name, name))
	require.NoError(t, err)
	key := fmt.Sprintf("rollback-%d", time.Now().UnixNano())
	input := &billing.PikewaySubscriptionBulkInput{SubscriptionIDs: []int64{first.ID}, Action: "extend", Days: 3, Confirm: true}
	result, _, err := service.PikewayBulkSubscriptionAction(ctx, key, input)
	require.NoError(t, err)
	require.Equal(t, 1, result.FailedCount)
	current, err := repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, current.ExpiresAt.Equal(first.ExpiresAt))
	_, err = integrationDB.ExecContext(ctx, fmt.Sprintf("DROP TRIGGER %s ON user_subscriptions", name))
	require.NoError(t, err)
	again, replay, err := service.PikewayBulkSubscriptionAction(ctx, key, input)
	require.NoError(t, err)
	require.True(t, replay)
	require.Equal(t, result, again)
}

func TestPikewaySubscriptionBulkConcurrentReplay(t *testing.T) {
	ctx := context.Background()
	client := committedEntitlementClient(t)
	user, err := client.User.Create().SetEmail("bulk-race@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	plan, err := client.SubscriptionPlan.Create().SetName("race chain").SetPrice(1).SetValidityDays(30).Save(ctx)
	require.NoError(t, err)
	repo := billingpostgres.NewUserSubscriptionRepository(client)
	service := billing.NewSubscriptionService(nil, repo, billingpostgres.NewSubscriptionMutations(client))
	sub, err := service.AssignSubscription(ctx, &billing.AssignSubscriptionInput{UserID: user.ID, PlanID: plan.ID})
	require.NoError(t, err)
	key := fmt.Sprintf("race-%d", time.Now().UnixNano())
	input := &billing.PikewaySubscriptionBulkInput{SubscriptionIDs: []int64{sub.ID}, Action: "extend", Days: 2, Confirm: true}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			result, _, e := service.PikewayBulkSubscriptionAction(ctx, key, input)
			if e != nil {
				t.Error(e)
				return
			}
			if result.SuccessCount != 1 {
				t.Errorf("unexpected result: %+v", result)
			}
		})
	}
	wg.Wait()
	current, err := repo.GetByID(ctx, sub.ID)
	require.NoError(t, err)
	require.True(t, current.ExpiresAt.Equal(sub.ExpiresAt.AddDate(0, 0, 2)))
}
