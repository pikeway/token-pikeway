package payment

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_recharge_offer_test.go checks tier boundaries, decimal rounding and partial settings updates.

// offerSettings supplies only the configuration reads used by checkout.
type offerSettings struct {
	settings.Repository
	values map[string]string
}

// offerCheckoutStore captures the immutable server draft before the local provider is invoked.
type offerCheckoutStore struct {
	CheckoutStore
	draft  CheckoutDraft
	writes int
}

// offerSelection records the fee-inclusive amount passed to instance selection.
type offerSelection struct {
	LoadBalancer
	amount float64
}

// offerProvider accepts local test checkout input without making an external request.
type offerProvider struct {
	Provider
	amount string
}

func TestQuoteRechargeOffer(t *testing.T) {
	for _, tc := range []struct {
		name, mode, currency                               string
		principal, rate, percent, payBase, credited, bonus float64
	}{
		{"bonus personal rate", "bonus", "CNY", 100, 1.5, 20, 100, 180, 30},
		{"discount personal rate", "discount", "CNY", 100, 1.5, 20, 80, 150, 30},
		{"bonus half cent", "bonus", "CNY", 1, 1.25, 10, 1, 1.38, .13},
		{"discount three decimal", "discount", "KWD", 1.005, 2, 10, .905, 2.01, .20},
		{"discount zero decimal", "discount", "JPY", 105, 1, 10, 95, 105, 10},
		{"discount rounds to zero", "discount", "CNY", .01, 1, 99.99, 0, .01, .01},
		{"invalid historical discount", "discount", "CNY", 100, 1, 100, 100, 100, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &PaymentConfig{BaseCurrency: tc.currency, RechargeBonusMode: tc.mode, RechargeBonusTiers: []RechargeBonusTier{{0, tc.percent}}}
			quote := QuoteRechargeOffer(cfg, tc.principal, tc.rate)
			require.Equal(t, tc.payBase, quote.PayBase)
			require.Equal(t, tc.credited, quote.Credited)
			require.InDelta(t, tc.bonus, quote.Bonus, 1e-10)
			order := &Order{OrderType: OrderTypeBalance, Amount: quote.Credited, ProviderSnapshot: map[string]any{"recharge_offer": rechargeOfferSnapshot(quote)}}
			raw, err := json.Marshal(order)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, order))
			require.InDelta(t, tc.bonus, OrderBonusAmount(order), 1e-10)
			require.InDelta(t, quote.Credited-tc.bonus, AffiliateRebateBasePoints(order), 1e-10)
		})
	}
	cfg := &PaymentConfig{RechargeBonusTiers: []RechargeBonusTier{{100, 20}, {10, 5}}}
	require.Equal(t, 5.0, QuoteRechargeOffer(cfg, 99.99, 1).Percent)
	require.Equal(t, 20.0, QuoteRechargeOffer(cfg, 100, 1).Percent)
	require.Zero(t, QuoteRechargeOffer(cfg, 9.99, 1).Percent)
	require.Equal(t, 100.0, QuoteRechargeOffer(&PaymentConfig{}, 100, 1).Credited)
}

func TestPrepareRechargeOfferSettings(t *testing.T) {
	bonus := "bonus"
	discount := "discount"
	tiers := []RechargeBonusTier{{100, 120}, {0, 10}}
	values, err := PreparePaymentConfigWithCurrent(UpdatePaymentConfigRequest{RechargeBonusTiers: &tiers, RechargeBonusMode: &bonus}, nil)
	require.NoError(t, err)
	require.JSONEq(t, `[{"min_amount":0,"bonus_percent":10},{"min_amount":100,"bonus_percent":120}]`, values[SettingRechargeBonusTiers])
	_, err = PreparePaymentConfigWithCurrent(UpdatePaymentConfigRequest{RechargeBonusMode: &discount}, values)
	require.Equal(t, "INVALID_RECHARGE_BONUS_TIERS", apperror.Reason(err))
	empty := []RechargeBonusTier{}
	values, err = PreparePaymentConfigWithCurrent(UpdatePaymentConfigRequest{RechargeBonusMode: &discount, RechargeBonusTiers: &empty}, values)
	require.NoError(t, err)
	require.Equal(t, "[]", values[SettingRechargeBonusTiers])
	require.Equal(t, discount, values[SettingRechargeBonusMode])
	for _, invalid := range [][]RechargeBonusTier{{{1, math.NaN()}}, {{1, -1}}, {{1.001, 10}}, {{1, 10.001}}, {{1, 1001}}, {{1, 10}, {1, 20}}, {{1e12, 1}}} {
		_, err := NormalizeRechargeBonusTiers(invalid, bonus)
		require.Error(t, err)
	}
	require.Equal(t, []RechargeBonusTier{{0, 10}, {100, 20}}, parseRechargeBonusTiers(`[{"min_amount":100,"bonus_percent":20},{"min_amount":100,"bonus_percent":30},{"min_amount":-1,"bonus_percent":10},{"min_amount":0,"bonus_percent":10}]`))
	require.Empty(t, parseRechargeBonusTiers("bad"))
}

func (s offerSettings) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	values := map[string]string{}
	for _, key := range keys {
		values[key] = s.values[key]
	}
	return values, nil
}

func (s *offerCheckoutStore) CreateCheckout(_ context.Context, draft CheckoutDraft) (*Order, error) {
	s.writes++
	s.draft = draft
	order := draft.Order.Clone()
	order.ID = 1
	order.ExpiresAt = time.Now().Add(time.Hour)
	return order, nil
}

func (s *offerCheckoutStore) PersistCheckoutResponse(context.Context, int64, *InstanceSelection, *CreatePaymentResponse) (*Order, error) {
	order := s.draft.Order.Clone()
	order.ID = 1
	return order, nil
}

func (s *offerSelection) SelectInstance(_ context.Context, _ string, _ PaymentType, _ Strategy, amount float64) (*InstanceSelection, error) {
	s.amount = amount
	return &InstanceSelection{ProviderKey: TypeAlipay, Config: map[string]string{}}, nil
}

func (p *offerProvider) CreatePayment(_ context.Context, req CreatePaymentRequest) (*CreatePaymentResponse, error) {
	p.amount = req.Amount
	return &CreatePaymentResponse{}, nil
}

func TestRechargeOfferServerCheckout(t *testing.T) {
	for _, mode := range []string{RechargeBonusModeBonus, RechargeBonusModeDiscount} {
		t.Run(mode, func(t *testing.T) {
			repo := offerSettings{values: map[string]string{settings.SettingKeyPaymentEnabled: "true", SettingBalanceRechargeMult: "2", SettingRechargeBonusMode: mode, SettingRechargeBonusTiers: `[{"min_amount":100,"bonus_percent":20}]`, SettingRechargeFeeRate: "2"}}
			config := NewConfigService(nil, settings.New(repo), nil, nil, ConfigurationRuntime{})
			store := &offerCheckoutStore{}
			selector := &offerSelection{}
			provider := &offerProvider{}
			personal := 1.5
			checkout := NewCheckout(store, config, selector, nil, CheckoutRuntime{
				User: func(context.Context, int64) (*Buyer, error) {
					return &Buyer{ID: 1, Status: EntityStatusActive, BalanceRechargeMultiplier: &personal}, nil
				},
				CreateProvider: func(string, string, map[string]string) (Provider, error) { return provider, nil },
			})
			expected := 102.0
			credited := 180.0
			if mode == RechargeBonusModeDiscount {
				expected, credited = 81.6, 150
			}
			request := CreateOrderRequest{UserID: 1, Amount: 100, PaymentType: TypeAlipay, ExpectedPayAmount: &expected, ExpectedCurrency: "CNY"}
			response, err := checkout.CreateOrder(t.Context(), request)
			require.NoError(t, err)
			require.Equal(t, credited, response.Amount)
			require.Equal(t, 30.0, response.BonusAmount)
			require.Equal(t, expected, selector.amount)
			require.Equal(t, FormatAmountForCurrency(expected, "CNY"), provider.amount)
			if mode == RechargeBonusModeDiscount {
				require.Equal(t, 80.0, store.draft.LimitAmount)
			}
			repo.values[SettingRechargeBonusTiers] = `[{"min_amount":100,"bonus_percent":25}]`
			if mode == RechargeBonusModeDiscount {
				_, err = checkout.CreateOrder(t.Context(), request)
				require.Equal(t, "PAYMENT_QUOTE_CHANGED", apperror.Reason(err))
				require.Equal(t, 1, store.writes)
			}
		})
	}
}

func TestRechargeOfferSnapshotsAndCurrency(t *testing.T) {
	personal := 1.5
	cfg := &PaymentConfig{BaseCurrency: "CNY", ExchangeRates: ExchangeRateSettings{"USD": 7}, RechargeBonusMode: RechargeBonusModeDiscount, RechargeBonusTiers: []RechargeBonusTier{{0, 20}}}
	quote := QuoteRechargeOffer(cfg, 100, personal)
	fee, _, pay, err := CalculateOrderSettlementAmounts(quote.PayBase, "CNY", FeeConfig{FixedFee: 1, FeeRate: 2}, "USD", cfg)
	require.NoError(t, err)
	require.Equal(t, 12.66, pay)
	draft := BuildCheckoutDraft(CreateOrderRequest{Amount: 100, OrderType: OrderTypeBalance}, &Buyer{BalanceRechargeMultiplier: &personal}, nil, cfg, quote.Credited, quote.PayBase, fee, &InstanceSelection{ProviderKey: TypeStripe, Config: map[string]string{"currency": "USD"}})
	require.Equal(t, 80.0, draft.Order.ProviderSnapshot["base_amount"])
	require.Equal(t, 11.43, draft.Order.ProviderSnapshot["settlement_base_amount"])
	require.Equal(t, 30.0, OrderBonusAmount(&draft.Order))
	cfg.RechargeBonusMode = RechargeBonusModeBonus
	require.Equal(t, 30.0, OrderBonusAmount(&draft.Order))
	subscription := Order{OrderType: OrderTypeSubscription, Amount: 100, ProviderSnapshot: map[string]any{}}
	pikewaySnapshotRechargeOffer(&subscription, CreateOrderRequest{Amount: 100, OrderType: OrderTypeSubscription}, &Buyer{}, cfg)
	require.NotContains(t, subscription.ProviderSnapshot, "recharge_offer")
	require.Zero(t, OrderBonusAmount(&subscription))
}
