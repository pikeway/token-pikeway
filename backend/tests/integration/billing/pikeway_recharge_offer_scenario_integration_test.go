//go:build integration

package billing_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/ent"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	billingpostgres "github.com/TokenFlux/TokenRouter/internal/billing/postgres"
	identitypostgres "github.com/TokenFlux/TokenRouter/internal/identity/postgres"
	"github.com/TokenFlux/TokenRouter/internal/payment"
	paymentpostgres "github.com/TokenFlux/TokenRouter/internal/payment/postgres"
)

// pikeway_recharge_offer_scenario_integration_test.go covers checkout.go, fulfillment.go
// and refund_workflow.go against migrated PostgreSQL and transaction-bound billing.

type offerRefundRights struct {
	payment.RefundRights
	balance *billingpostgres.BalanceStore
}

type offerRefundProvider struct {
	payment.Provider
	amount string
	status string
}

func (r offerRefundRights) DeductBalance(ctx context.Context, id int64, amount float64) (float64, error) {
	return r.balance.DeductRefundBalance(ctx, id, amount)
}

func (r offerRefundRights) CompensateBalance(ctx context.Context, id int64, amount float64) error {
	return r.balance.CompensateRefundBalance(ctx, id, amount)
}

func (*offerRefundProvider) ProviderKey() string { return payment.TypeStripe }

func (p *offerRefundProvider) Refund(_ context.Context, req payment.RefundRequest) (*payment.RefundResponse, error) {
	p.amount = req.Amount
	return &payment.RefundResponse{RefundID: "re_offer", Status: p.status}, nil
}

func TestRechargeOfferFulfillmentAndRefund(t *testing.T) {
	client := committedEntitlementClient(t)
	ctx := t.Context()
	for i, tc := range []struct {
		mode                     string
		credited, payBase, bonus float64
		partial                  bool
		failRefund               bool
	}{
		{"bonus", 180, 100, 30, false, false},
		{"discount", 150, 80, 30, false, false},
		{"bonus", 180, 100, 30, true, false},
		{"discount", 150, 80, 30, true, true},
	} {
		t.Run(fmt.Sprintf("%s-partial-%t-failure-%t", tc.mode, tc.partial, tc.failRefund), func(t *testing.T) {
			user, err := client.User.Create().SetEmail(fmt.Sprintf("offer-%d@example.invalid", i)).SetPasswordHash("fixture").SetBalanceRechargeMultiplier(1.5).Save(ctx)
			require.NoError(t, err)
			cfg := &payment.PaymentConfig{BaseCurrency: "CNY", BalanceRechargeMultiplier: 2, RechargeBonusMode: tc.mode, RechargeBonusTiers: []payment.RechargeBonusTier{{MinAmount: 100, BonusPercent: 20}}}
			quote := payment.QuoteRechargeOffer(cfg, 100, *user.BalanceRechargeMultiplier)
			fee := payment.CalculatePayAmountWithFeeForCurrency(quote.PayBase, payment.FeeConfig{FixedFee: 1, FeeRate: 2}, "CNY")
			store := paymentpostgres.NewOrderStore(client)
			draft := payment.BuildCheckoutDraft(payment.CreateOrderRequest{UserID: user.ID, Amount: 100, PaymentType: payment.TypeStripe, OrderType: payment.OrderTypeBalance}, &payment.Buyer{ID: user.ID, Email: user.Email, BalanceRechargeMultiplier: user.BalanceRechargeMultiplier}, nil, cfg, quote.Credited, quote.PayBase, fee, &payment.InstanceSelection{ProviderKey: payment.TypeStripe, Config: map[string]string{"currency": "CNY"}})
			require.Equal(t, tc.payBase, draft.LimitAmount)
			order, err := store.CreateCheckout(ctx, draft)
			require.NoError(t, err)
			require.Equal(t, tc.credited, order.Amount)
			require.Equal(t, tc.bonus, order.BonusAmount)
			require.Equal(t, tc.credited-tc.bonus, payment.AffiliateRebateBasePoints(order))
			// Live terms change before payment; all entitlement and refund inputs remain saved.
			cfg.RechargeBonusTiers = nil
			require.NoError(t, client.User.UpdateOneID(user.ID).SetBalanceRechargeMultiplier(3).Exec(ctx))
			require.NoError(t, client.PaymentOrder.UpdateOneID(order.ID).SetStatus(payment.OrderStatusPaid).SetPaidAt(time.Now()).SetPaymentTradeNo("pi_offer").Exec(ctx))
			redeem := billing.NewRedeemService(billingpostgres.NewRedeemCodeRepository(client), billingUsersForContract{identitypostgres.NewUserStore(client, integrationDB)}, nil, nil, nil,
				billingpostgres.NewRedeemMutations(client, billingpostgres.RedeemWriters{Balances: billingpostgres.NewBalanceStore(client), Concurrency: identitypostgres.NewConcurrencyStore(client)}), nil, nil, billing.RedeemRuntime{})
			fulfillment := payment.NewFulfillment(store, nil, nil, redeem, nil, payment.FulfillmentRuntime{})
			// Fail after the wallet mutation so the billing transaction must roll
			// back the entitlement, issued credential and usage together.
			if i == 0 {
				_, err = integrationDB.ExecContext(ctx, `CREATE FUNCTION pikeway_offer_reject_usage() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture usage rejection'; END; $$; CREATE TRIGGER pikeway_offer_reject_usage BEFORE INSERT ON redeem_code_usages FOR EACH ROW EXECUTE FUNCTION pikeway_offer_reject_usage()`)
				require.NoError(t, err)
				t.Cleanup(func() {
					_, cleanupErr := integrationDB.ExecContext(context.Background(), `DROP TRIGGER IF EXISTS pikeway_offer_reject_usage ON redeem_code_usages; DROP FUNCTION IF EXISTS pikeway_offer_reject_usage()`)
					require.NoError(t, cleanupErr)
				})
				require.Error(t, fulfillment.ExecuteBalanceFulfillment(ctx, order.ID))
				unchanged, readErr := client.User.Get(ctx, user.ID)
				require.NoError(t, readErr)
				require.Zero(t, unchanged.Balance)
				require.Zero(t, unchanged.TotalRecharged)
				count, readErr := client.RedeemCode.Query().Count(ctx)
				require.NoError(t, readErr)
				require.Zero(t, count)
				_, err = integrationDB.ExecContext(ctx, `DROP TRIGGER pikeway_offer_reject_usage ON redeem_code_usages; DROP FUNCTION pikeway_offer_reject_usage()`)
				require.NoError(t, err)
			}
			require.NoError(t, fulfillment.ExecuteBalanceFulfillment(ctx, order.ID))
			require.NoError(t, fulfillment.ExecuteBalanceFulfillment(ctx, order.ID))
			savedUser, err := client.User.Get(ctx, user.ID)
			require.NoError(t, err)
			require.Equal(t, tc.credited, savedUser.Balance)
			require.Equal(t, tc.credited, savedUser.TotalRecharged)
			refundStore := paymentpostgres.NewRefundStore(client, func(tx *ent.Tx) payment.RefundRights {
				return offerRefundRights{balance: billingpostgres.BalanceInTx(tx)}
			})
			provider := &offerRefundProvider{status: payment.ProviderStatusSuccess}
			if tc.failRefund {
				provider.status = payment.ProviderStatusFailed
			}
			workflow := payment.NewRefundWorkflow(refundStore, payment.RefundRuntime{
				Instance: func(context.Context, *payment.Order) (*payment.ProviderInstance, error) {
					return &payment.ProviderInstance{RefundEnabled: true}, nil
				},
				User: func(ctx context.Context, id int64) (*payment.RefundUser, error) {
					u, err := client.User.Get(ctx, id)
					if err != nil {
						return nil, err
					}
					return &payment.RefundUser{Balance: u.Balance}, nil
				},
				Provider: func(context.Context, *payment.Order) (payment.Provider, error) { return provider, nil },
			})
			refundUnits := tc.credited
			if tc.partial {
				refundUnits /= 2
			}
			plan, result, err := workflow.PrepareRefund(ctx, order.ID, refundUnits, "campaign test", false, true)
			require.NoError(t, err)
			require.Nil(t, result)
			result, err = workflow.ExecuteRefund(ctx, plan)
			require.NoError(t, err)
			expectedGateway := payment.CalculateGatewayRefundAmount(tc.credited, fee.PayAmount, refundUnits, "CNY")
			require.Equal(t, payment.FormatAmountForCurrency(expectedGateway, "CNY"), provider.amount)
			savedUser, err = client.User.Get(ctx, user.ID)
			require.NoError(t, err)
			expectedBalance := tc.credited - refundUnits
			if tc.failRefund {
				expectedBalance = tc.credited
				require.Equal(t, payment.RefundResultFailed, result.Status)
			} else {
				require.True(t, result.Success)
			}
			require.Equal(t, expectedBalance, savedUser.Balance)
		})
	}
}
