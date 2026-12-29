//go:build integration

package billing_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	billingpostgres "github.com/TokenFlux/TokenRouter/internal/billing/postgres"
	identitypostgres "github.com/TokenFlux/TokenRouter/internal/identity/postgres"
)

// TestRedeemShortensSubscription redeems codes with negative days against a
// running subscription with one queued renewal.
func TestRedeemShortensSubscription(t *testing.T) {
	ctx := context.Background()
	client := committedEntitlementClient(t)
	user, err := client.User.Create().SetEmail("test-shorten@example.com").SetPasswordHash("hash").Save(ctx)
	require.NoError(t, err)
	plan, err := client.SubscriptionPlan.Create().SetName("test shorten").SetPrice(1).SetValidityDays(30).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.SubscriptionPlan.DeleteOneID(plan.ID).Exec(ctx) })
	repo := billingpostgres.NewRedeemCodeRepository(client)
	admin := billing.NewRedeemAdmin(repo, billingpostgres.NewRedeemAdministrationMutations(client), time.Now)
	subs := billing.NewSubscriptionService(subscriptionContractEmptyGroups{}, billingpostgres.NewUserSubscriptionRepository(client), billingpostgres.NewSubscriptionMutations(client))
	service := billing.NewRedeemService(repo, billingUsersForContract{identitypostgres.NewUserStore(client, integrationDB)}, subs, nil, nil,
		billingpostgres.NewRedeemMutations(client, billingpostgres.RedeemWriters{Balances: billingpostgres.NewBalanceStore(client), Concurrency: identitypostgres.NewConcurrencyStore(client)}), nil, nil, billing.RedeemRuntime{})
	redeem := func(days int) error {
		codes, err := admin.GenerateRedeemCodes(ctx, &billing.GenerateRedeemCodesInput{Count: 1, Type: billing.RedeemTypeSubscription, PlanID: &plan.ID, ValidityDays: &days})
		require.NoError(t, err)
		_, err = service.Redeem(ctx, user.ID, codes[0].Code)
		stored, readErr := repo.GetByID(ctx, codes[0].ID)
		require.NoError(t, readErr)
		require.Equal(t, err == nil, stored.UsedCount == 1, "a failed code stays usable")
		return err
	}
	active := func() []billing.UserSubscription {
		all, err := subs.ListUserSubscriptions(ctx, user.ID)
		require.NoError(t, err)
		var out []billing.UserSubscription
		for _, sub := range all {
			if sub.ExpiresAt.After(time.Now()) {
				out = append(out, sub)
			}
		}
		return out
	}
	lasts := func(days int) {
		t.Helper()
		var end time.Time
		for _, sub := range active() {
			if sub.ExpiresAt.After(end) {
				end = sub.ExpiresAt
			}
		}
		require.WithinDuration(t, time.Now().AddDate(0, 0, days), end, 2*time.Hour)
	}

	require.ErrorIs(t, redeem(-5), billing.ErrRedeemNothingToShorten)
	require.NoError(t, redeem(10))
	require.NoError(t, redeem(20))
	require.Len(t, active(), 2)
	lasts(30)
	require.NoError(t, redeem(-5)) // only the queued renewal gets shorter
	require.Len(t, active(), 2)
	lasts(25)
	require.NoError(t, redeem(-18)) // removes the renewal and 3 days of the running one
	require.Len(t, active(), 1)
	lasts(7)
	require.NoError(t, redeem(-30)) // more than is left ends it now
	require.Empty(t, active())
	require.ErrorIs(t, redeem(-1), billing.ErrRedeemNothingToShorten)

	zero, add := 0, 5
	for _, input := range []billing.GenerateRedeemCodesInput{{Type: billing.RedeemTypeSubscription, PlanID: &plan.ID, ValidityDays: &zero}, {Type: billing.RedeemTypeBalance, Value: 1, ValidityDays: &add}} {
		input.Count = 1
		_, err := admin.GenerateRedeemCodes(ctx, &input)
		require.ErrorContains(t, err, "validity_days")
	}
	// The same code with other days is a different request.
	minus := -3
	_, err = service.IssueAndRedeem(ctx, billing.IssueAndRedeemInput{UserID: user.ID, Code: "shorten-terms", Type: billing.RedeemTypeSubscription, PlanID: &plan.ID, ValidityDays: &add})
	require.NoError(t, err)
	_, err = service.IssueAndRedeem(ctx, billing.IssueAndRedeemInput{UserID: user.ID, Code: "shorten-terms", Type: billing.RedeemTypeSubscription, PlanID: &plan.ID, ValidityDays: &minus})
	require.ErrorContains(t, err, "different terms")
}
