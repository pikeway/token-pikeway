package payment

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_recharge_offer.go validates recharge campaigns and calculates immutable order
// terms after selecting the buyer's effective multiplier. Monetary arithmetic
// remains decimal until the rounded results cross the existing API boundary.

const (
	SettingRechargeBonusTiers  = "RECHARGE_BONUS_TIERS"
	SettingRechargeBonusMode   = "RECHARGE_BONUS_MODE"
	SettingRechargeBonusNotice = "RECHARGE_BONUS_NOTICE"
	RechargeBonusModeBonus     = "bonus"
	RechargeBonusModeDiscount  = "discount"
)

// RechargeBonusTier applies one percentage to the entire qualifying principal.
type RechargeBonusTier struct {
	MinAmount    float64 `json:"min_amount"`    // inclusive original base-currency principal
	BonusPercent float64 `json:"bonus_percent"` // extra credit or price reduction percentage
}

// RechargeOffer records server-calculated campaign terms in the provider snapshot.
type RechargeOffer struct {
	Mode       string  `json:"mode"`         // selected campaign mode
	Principal  float64 `json:"principal"`    // original base-currency input
	Multiplier float64 `json:"multiplier"`   // effective account recharge rate
	PayBase    float64 `json:"pay_base"`     // discounted base-currency principal before FX and fees
	Credited   float64 `json:"credited"`     // total delivered account units
	Bonus      float64 `json:"bonus_amount"` // free account units excluded from affiliate rebates
	Percent    float64 `json:"percent"`      // matched percentage
}

// NormalizeRechargeBonusMode retains the upstream blank-as-bonus convention.
func NormalizeRechargeBonusMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", RechargeBonusModeBonus:
		return RechargeBonusModeBonus, true
	case RechargeBonusModeDiscount:
		return RechargeBonusModeDiscount, true
	default:
		return RechargeBonusModeBonus, false
	}
}

// NormalizeRechargeBonusTiers validates administrator input and sorts a copy.
func NormalizeRechargeBonusTiers(tiers []RechargeBonusTier, mode string) ([]RechargeBonusTier, error) {
	if len(tiers) > 20 {
		return nil, fmt.Errorf("recharge offers support at most 20 tiers")
	}
	out := make([]RechargeBonusTier, 0, len(tiers))
	seen := map[float64]bool{}
	for _, tier := range tiers {
		if !validOfferValue(tier.MinAmount, PaymentAmountCeiling-0.01) || !validOfferValue(tier.BonusPercent, 1000) || (mode == RechargeBonusModeDiscount && tier.BonusPercent >= 100) {
			return nil, fmt.Errorf("tier thresholds must be nonnegative amounts below 1000000000000; percentages must be 0–1000 (discounts below 100), with at most two decimals")
		}
		if seen[tier.MinAmount] {
			return nil, fmt.Errorf("duplicate recharge offer threshold")
		}
		seen[tier.MinAmount] = true
		out = append(out, tier)
	}
	slices.SortFunc(out, func(a, b RechargeBonusTier) int {
		return decimal.NewFromFloat(a.MinAmount).Cmp(decimal.NewFromFloat(b.MinAmount))
	})
	return out, nil
}

func validOfferValue(value, ceiling float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= ceiling && decimal.NewFromFloat(value).Equal(decimal.NewFromFloat(value).Round(2))
}

// parseRechargeBonusTiers ignores malformed historical entries and keeps the first duplicate.
func parseRechargeBonusTiers(raw string) []RechargeBonusTier {
	var decoded []RechargeBonusTier
	out := []RechargeBonusTier{}
	if json.Unmarshal([]byte(raw), &decoded) != nil {
		return out
	}
	seen := map[float64]bool{}
	for _, tier := range decoded {
		if _, err := NormalizeRechargeBonusTiers([]RechargeBonusTier{tier}, RechargeBonusModeBonus); err != nil || seen[tier.MinAmount] {
			continue
		}
		seen[tier.MinAmount] = true
		out = append(out, tier)
	}
	slices.SortFunc(out, func(a, b RechargeBonusTier) int {
		return decimal.NewFromFloat(a.MinAmount).Cmp(decimal.NewFromFloat(b.MinAmount))
	})
	return out
}

// prepareRechargeOfferSettings checks mode-only changes against the saved tiers.
func prepareRechargeOfferSettings(req UpdatePaymentConfigRequest, current, values map[string]string) error {
	if req.RechargeBonusNotice != nil {
		if utf8.RuneCountInString(*req.RechargeBonusNotice) > 10000 {
			return apperror.BadRequest("INVALID_RECHARGE_BONUS_NOTICE", "campaign notice exceeds 10000 characters")
		}
		values[SettingRechargeBonusNotice] = *req.RechargeBonusNotice
	}
	if req.RechargeBonusTiers == nil && req.RechargeBonusMode == nil {
		return nil
	}
	mode, _ := NormalizeRechargeBonusMode(current[SettingRechargeBonusMode])
	if req.RechargeBonusMode != nil {
		var valid bool
		mode, valid = NormalizeRechargeBonusMode(*req.RechargeBonusMode)
		if !valid {
			return apperror.BadRequest("INVALID_RECHARGE_BONUS_MODE", "recharge bonus mode must be bonus or discount")
		}
		values[SettingRechargeBonusMode] = mode
	}
	tiers := parseRechargeBonusTiers(current[SettingRechargeBonusTiers])
	if req.RechargeBonusTiers != nil {
		tiers = *req.RechargeBonusTiers
	}
	normalized, err := NormalizeRechargeBonusTiers(tiers, mode)
	if err != nil {
		return apperror.BadRequest("INVALID_RECHARGE_BONUS_TIERS", err.Error())
	}
	if req.RechargeBonusTiers != nil {
		encoded, err := json.Marshal(normalized)
		if err != nil {
			return err
		}
		values[SettingRechargeBonusTiers] = string(encoded)
	}
	return nil
}

// QuoteRechargeOffer composes campaigns with the already selected account rate.
// Discount rounding uses the pricing base currency before settlement conversion.
// @project-doc docs/domains/payments_and_entitlements.md#recharge_offers
func QuoteRechargeOffer(cfg *PaymentConfig, principal, multiplier float64) RechargeOffer {
	mode, _ := NormalizeRechargeBonusMode(cfg.RechargeBonusMode)
	quote := RechargeOffer{Mode: mode, Principal: principal, Multiplier: multiplier, PayBase: principal, Credited: CalculateCreditedBalance(principal, multiplier)}
	var percent float64
	var threshold float64 = -1
	for _, tier := range cfg.RechargeBonusTiers {
		if tier.MinAmount <= principal && tier.MinAmount > threshold && validOfferValue(tier.BonusPercent, 1000) {
			threshold, percent = tier.MinAmount, tier.BonusPercent
		}
	}
	if percent <= 0 || !IsValidCreditedBalance(quote.Credited) {
		return quote
	}
	base := decimal.NewFromFloat(quote.Credited)
	if mode == RechargeBonusModeDiscount {
		if percent >= 100 {
			return quote
		}
		quote.PayBase = decimal.NewFromFloat(principal).Mul(decimal.NewFromInt(100).Sub(decimal.NewFromFloat(percent))).Div(decimal.NewFromInt(100)).Round(int32(CurrencyMaxFractionDigits(cfg.EffectiveBaseCurrency()))).InexactFloat64()
		if quote.PayBase >= principal {
			return quote
		}
		paidCredit := CalculateCreditedBalance(quote.PayBase, multiplier)
		quote.Bonus = base.Sub(decimal.NewFromFloat(paidCredit)).Round(2).InexactFloat64()
	} else {
		quote.Bonus = base.Mul(decimal.NewFromFloat(percent)).Div(decimal.NewFromInt(100)).Round(2).InexactFloat64()
		quote.Credited = base.Add(decimal.NewFromFloat(quote.Bonus)).InexactFloat64()
	}
	quote.Percent = percent
	return quote
}

// OrderBonusAmount reads persisted campaign units without consulting live settings.
func OrderBonusAmount(order *Order) float64 {
	if order == nil || order.OrderType != OrderTypeBalance {
		return 0
	}
	raw, ok := order.ProviderSnapshot["recharge_offer"].(map[string]any)
	if !ok {
		return 0
	}
	bonus, valid := snapshotFloatValue(raw["bonus_amount"])
	if !valid || bonus < 0 || bonus > order.Amount {
		return 0
	}
	return bonus
}

// rechargeOfferSnapshot uses decimal text so JSON round trips preserve money exactly.
func rechargeOfferSnapshot(quote RechargeOffer) map[string]any {
	return map[string]any{
		"mode":         quote.Mode,
		"principal":    decimal.NewFromFloat(quote.Principal).String(),
		"multiplier":   decimal.NewFromFloat(quote.Multiplier).String(),
		"pay_base":     decimal.NewFromFloat(quote.PayBase).String(),
		"credited":     decimal.NewFromFloat(quote.Credited).String(),
		"bonus_amount": decimal.NewFromFloat(quote.Bonus).String(),
		"percent":      decimal.NewFromFloat(quote.Percent).String(),
	}
}

// pikewayRechargeOrderAmounts feeds the existing checkout validation and settlement pipeline.
func pikewayRechargeOrderAmounts(cfg *PaymentConfig, principal, multiplier float64) (float64, float64) {
	quote := QuoteRechargeOffer(cfg, principal, multiplier)
	return quote.Credited, quote.PayBase
}

// pikewaySnapshotRechargeOffer records the same server-owned buyer and config observation.
func pikewaySnapshotRechargeOffer(order *Order, req CreateOrderRequest, user *Buyer, cfg *PaymentConfig) {
	if req.OrderType != OrderTypeBalance || req.Amount <= 0 {
		return
	}
	if rates, err := ResolveBalanceRechargeRates(cfg.BalanceRechargeMultiplier, user.BalanceRechargeMultiplier); err == nil {
		order.ProviderSnapshot["recharge_offer"] = rechargeOfferSnapshot(QuoteRechargeOffer(cfg, req.Amount, rates.Effective))
	}
}

// pikewayReadRechargeOfferConfig applies tolerant stored campaign parsing.
func pikewayReadRechargeOfferConfig(cfg *PaymentConfig, values map[string]string) {
	cfg.RechargeBonusMode, _ = NormalizeRechargeBonusMode(values[SettingRechargeBonusMode])
	cfg.RechargeBonusTiers = parseRechargeBonusTiers(values[SettingRechargeBonusTiers])
	cfg.RechargeBonusNotice = values[SettingRechargeBonusNotice]
}

// pikewayPaymentConfigReadKeys includes campaign companions in the coordinated partial write.
func pikewayPaymentConfigReadKeys() []string {
	return append(slices.Clone(exchangeRateKeys), SettingRechargeBonusTiers, SettingRechargeBonusMode)
}

// pikewayRebatePurchasedPoints excludes free campaign units from balance rebates.
func pikewayRebatePurchasedPoints(order *Order, points float64) float64 {
	if order.OrderType == OrderTypeBalance {
		return decimal.NewFromFloat(points).Sub(decimal.NewFromFloat(OrderBonusAmount(order))).InexactFloat64()
	}
	return points
}
