//go:build integration

package billing_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// pikeway_reasoning_scenario_integration_test.go passes pricing.CalculateCost
// output into postgres.SettlementStore.Apply to verify effort amounts, rollback,
// persistent deduplication and eight-versus-ten-place monetary precision.

func TestReasoningPricingSettlementPrecisionAndRollback(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	repo := newSettlementFixture(integrationDB)
	user := mustCreateUser(t, client, &identity.User{Email: uuid.NewString() + "@test.local", PasswordHash: "hash", Balance: 10})
	group := mustCreateGroup(t, client, &routing.Group{Name: uuid.NewString()})
	key := mustCreateApiKey(t, client, &apikey.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + uuid.NewString(), Name: "effort"})
	limit := 100.0
	plan := mustCreatePlan(t, client, &billing.SubscriptionPlan{Name: uuid.NewString(), DailyLimitUSD: &limit})
	sub := mustCreateSubscription(t, client, &billing.UserSubscription{UserID: user.ID, PlanID: plan.ID, DailyLimitUSD: &limit})
	resolved := &pricing.ResolvedPricing{Mode: pricing.BillingModeToken, BasePricing: &pricing.ModelPricing{
		InputPricePerToken: 0.0000001234, ReasoningEffortMultipliers: map[string]float64{"high": 2.5},
	}}
	cost, err := pricing.CalculateCost(resolved, pricing.CostInput{Tokens: pricing.UsageTokens{InputTokens: 1}, RateMultiplier: 1, ReasoningEffort: "high"})
	require.NoError(t, err)
	require.InDelta(t, 0.0000003085, cost.ActualCost, 1e-18)
	cmd := &billing.UsageBillingCommand{
		RequestID: uuid.NewString(), APIKeyID: key.ID, UserID: user.ID,
		GroupID: &group.ID, BillableAmountUSD: cost.ActualCost, APIKeyQuotaCost: cost.ActualCost, APIKeyRateLimitCost: cost.ActualCost,
		APIKeyBillingMode: billing.APIKeyBillingModeBalance,
	}
	// Reject the key update after wallet mutation so the transaction must undo
	// the wallet and durable request claim before the same request retries.
	_, err = integrationDB.ExecContext(ctx, `CREATE FUNCTION pikeway_reasoning_reject_key() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected key update failure'; END $$`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DROP FUNCTION IF EXISTS pikeway_reasoning_reject_key() CASCADE`)
	})
	_, err = integrationDB.ExecContext(ctx, `CREATE TRIGGER pikeway_reasoning_reject_key BEFORE UPDATE ON api_keys FOR EACH ROW EXECUTE FUNCTION pikeway_reasoning_reject_key()`)
	require.NoError(t, err)
	_, err = repo.Apply(ctx, cmd)
	require.ErrorContains(t, err, "injected key update failure")
	_, err = integrationDB.ExecContext(ctx, `DROP TRIGGER pikeway_reasoning_reject_key ON api_keys`)
	require.NoError(t, err)
	var balance string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance::text FROM users WHERE id=$1`, user.ID).Scan(&balance))
	require.Equal(t, "10.00000000", balance)
	var claims int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM usage_billing_dedup WHERE request_id=$1`, cmd.RequestID).Scan(&claims))
	require.Zero(t, claims)
	first, err := repo.Apply(ctx, cmd)
	require.NoError(t, err)
	require.True(t, first.Applied)
	replay, err := repo.Apply(ctx, cmd)
	require.NoError(t, err)
	require.False(t, replay.Applied)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance::text FROM users WHERE id=$1`, user.ID).Scan(&balance))
	require.Equal(t, "9.99999969", balance)
	var quota string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT quota_used::text FROM api_keys WHERE id=$1`, key.ID).Scan(&quota))
	require.Equal(t, "0.00000031", quota)
	// Subscription usage retains all ten decimal places of the same effort cost.
	cmd.RequestID = uuid.NewString()
	cmd.APIKeyBillingMode = billing.APIKeyBillingModeSubscription
	cmd.PreferredSubscriptionID = &sub.ID
	first, err = repo.Apply(ctx, cmd)
	require.NoError(t, err)
	require.True(t, first.Applied)
	var usage string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT daily_usage_usd::text FROM user_subscriptions WHERE id=$1`, sub.ID).Scan(&usage))
	require.Equal(t, "0.0000003085", usage)
	replay, err = repo.Apply(ctx, cmd)
	require.NoError(t, err)
	require.False(t, replay.Applied)
}
