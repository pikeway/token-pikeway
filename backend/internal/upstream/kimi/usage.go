package kimi

import (
	"context"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream/internal/usageclient"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usagecontract"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// usage.go queries Kimi coding quotas and wallet balances and converts them to
// shared usage observations.
// Two plan shapes exist. Older plans report limits[].detail (five hours) and
// usage (weekly) as limit and remaining counts. Newer plans report used_ratio
// fractions in usages.limit_5h, limit_7d, limit_month_total and
// limit_month_code. Malformed windows are skipped instead of shown as unused.
//
// The coding adapter converts these observations to shared percentage limits,
// whose consumer validates finite nonnegative usage. The balance adapter
// instead reads available_balance as a finite CNY amount, including wallet
// debt. Both queries use fixed paths on the supplied base and delegate bounded
// response handling to usageclient; optional reset text is normalized
// separately from the observed amounts.

// KimiCodingUsageAdapter reads coding-plan windows as normalized percentage
// limits for provider queries.
type KimiCodingUsageAdapter struct{}

// KimiBalanceUsageAdapter reads the reported CNY wallet balance for provider
// queries.
type KimiBalanceUsageAdapter struct{}

// ParseKimiUsageTiers returns the five-hour, weekly and monthly windows present
// in body, in that order. A ratio window wins over the older weekly counts. The
// two monthly limits each stop the account, so the fuller one is reported with
// the later reset.
func ParseKimiUsageTiers(body []byte) []usageview.PercentageQuotaWindow {
	var tiers []usageview.PercentageQuotaWindow
	add := func(tier usageview.PercentageQuotaWindow, ok bool) bool {
		if ok {
			tiers = append(tiers, tier)
		}
		return ok
	}

	found := false
	for _, item := range gjson.GetBytes(body, "limits").Array() {
		if found = add(kimiCountWindow(item.Get("detail"), "5h")); found {
			break
		}
	}
	if !found {
		add(kimiRatioWindow(body, "limit_5h", "5h"))
	}
	if !add(kimiRatioWindow(body, "limit_7d", "7d")) {
		add(kimiCountWindow(gjson.GetBytes(body, "usage"), "7d"))
	}

	monthly, ok := kimiRatioWindow(body, "limit_month_total", "monthly")
	if code, hasCode := kimiRatioWindow(body, "limit_month_code", "monthly"); hasCode {
		monthly.Window = code.Window
		monthly.UsedPercent = max(monthly.UsedPercent, code.UsedPercent)
		// Both values are UTC RFC3339 text, whose order is the time order.
		monthly.ResetAt = max(monthly.ResetAt, code.ResetAt)
		ok = true
	}
	add(monthly, ok)
	return tiers
}

// kimiCountWindow converts limit and remaining counts to a used percentage.
func kimiCountWindow(node gjson.Result, window string) (usageview.PercentageQuotaWindow, bool) {
	limit, okLimit := usageclient.ParseFloat64(node.Get("limit").Value())
	remaining, okRemaining := usageclient.ParseFloat64(node.Get("remaining").Value())
	if !okLimit || !okRemaining || !usageview.ValidFiniteNumber(limit) || limit <= 0 || !(remaining >= 0 && remaining <= limit) {
		return usageview.PercentageQuotaWindow{}, false
	}
	return usageview.PercentageQuotaWindow{
		Window:      window,
		UsedPercent: (limit - remaining) / limit * 100,
		ResetAt:     usageclient.NormalizeResetTime(node.Get("resetTime").Value()),
	}, true
}

// kimiRatioWindow reads usages.<key>, whose used_ratio is a fraction of one.
func kimiRatioWindow(body []byte, key, window string) (usageview.PercentageQuotaWindow, bool) {
	node := gjson.GetBytes(body, "usages."+key)
	ratio, ok := usageclient.ParseFloat64(node.Get("used_ratio").Value())
	if !ok || !(ratio >= 0 && ratio <= 1) {
		return usageview.PercentageQuotaWindow{}, false
	}
	return usageview.PercentageQuotaWindow{
		Window:      window,
		UsedPercent: ratio * 100,
		ResetAt:     usageclient.NormalizeResetTime(node.Get("reset_time").Value()),
	}, true
}

// Name returns the registry identifier for Kimi coding-plan usage queries.
func (*KimiCodingUsageAdapter) Name() string { return usageview.UpstreamUsageAdapterKimiCoding }

// Query reads the fixed coding usage endpoint and returns normalized percentage
// windows. It requires a stable request with usable callbacks; endpoint
// construction retains a requested coding prefix, and unusable windows or
// unsuccessful HTTP status return shared usage errors.
func (*KimiCodingUsageAdapter) Query(ctx context.Context, input *usagecontract.Request) (*usageview.UpstreamUsageInfo, error) {
	client := usageclient.New(input)
	endpoint, err := usageclient.FixedUsageEndpoint(client.BaseURL, "/v1/usages", true)
	if err != nil {
		return nil, usageview.ErrUpstreamUsageConfigInvalid.WithCause(err)
	}
	body, status, err := client.GetURL(ctx, endpoint, true)
	if err != nil {
		return nil, err
	}
	if err := usageclient.UpstreamUsageHTTPError(status, true); err != nil {
		return nil, err
	}
	tiers := ParseKimiUsageTiers(body)
	return usageclient.PercentageUsageLimits("kimi", tiers)
}

// Name returns the registry identifier for Kimi CNY wallet-balance queries.
func (*KimiBalanceUsageAdapter) Name() string { return usageview.UpstreamUsageAdapterKimiBalance }

// Query reads the fixed balance endpoint and returns a finite CNY remainder,
// including negative balances. It requires a stable request with usable
// callbacks and rejects a nonzero gjson integer interpretation of code, or an
// absent, unparseable, or nonfinite available_balance.
func (*KimiBalanceUsageAdapter) Query(ctx context.Context, input *usagecontract.Request) (*usageview.UpstreamUsageInfo, error) {
	client := usageclient.New(input)
	endpoint, err := usageclient.FixedUsageEndpoint(client.BaseURL, "/v1/users/me/balance", false)
	if err != nil {
		return nil, usageview.ErrUpstreamUsageConfigInvalid.WithCause(err)
	}
	body, status, err := client.GetURL(ctx, endpoint, true)
	if err != nil {
		return nil, err
	}
	if err := usageclient.UpstreamUsageHTTPError(status, true); err != nil {
		return nil, err
	}
	if code := gjson.GetBytes(body, "code"); code.Exists() && code.Int() != 0 {
		return nil, usageview.ErrUpstreamUsageInvalidResponse
	}
	value, ok := usageclient.ParseFloat64(gjson.GetBytes(body, "data.available_balance").Value())
	if !ok || !usageview.ValidFiniteNumber(value) {
		return nil, usageview.ErrUpstreamUsageInvalidResponse
	}
	return &usageview.UpstreamUsageInfo{
		Provider: "kimi",
		Mode:     "balance",
		Unit:     "CNY",
		Balance:  &usageview.UpstreamUsageAmount{Remaining: &value},
	}, nil
}
