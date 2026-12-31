package commandcode

import (
	"context"
	"errors"
	"math"
	"net/url"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream/internal/usageclient"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usagecontract"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// usage.go reads the credits and usage windows of a Command Code account from
// the read-only endpoints that the official CLI uses. Amounts are US dollars.
//
// Rolling windows limit only the credits included in a plan. While purchased
// credits remain the upstream skips the window check, so the result then uses
// the balance mode, which keeps the windows visible but not binding.

// planNames are the display names of the official CLI.
var planNames = map[string]string{
	"individual-go":       "Go",
	"individual-goat":     "GOAT",
	"individual-pro":      "Pro",
	"individual-pro-v1":   "Pro",
	"individual-provider": "Provider",
	"individual-max":      "Max",
	"individual-ultra":    "Ultra",
	"teams-pro":           "Teams Pro",
}

// UsageAdapter queries Command Code credits and windows.
type UsageAdapter struct{}

// Name returns the registry identifier for Command Code usage queries.
func (*UsageAdapter) Name() string { return usageview.UpstreamUsageAdapterCommandCode }

// Query returns the total credits with the five-hour, weekly and monthly
// windows. An unknown organization fails the query, because the personal wallet
// of a member says nothing about the organization's credits. A failed plan or
// summary query only omits the monthly window.
func (*UsageAdapter) Query(ctx context.Context, input *usagecontract.Request) (*usageview.UpstreamUsageInfo, error) {
	client := usageclient.New(input)
	identity, err := alphaData(ctx, client, "/alpha/whoami", nil)
	if err != nil {
		return nil, err
	}
	// A personal account must not send orgId; an empty value is rejected.
	query := url.Values{}
	if org := strings.TrimSpace(identity.Get("org.id").String()); org != "" {
		query.Set("orgId", org)
	}
	billing, err := alphaData(ctx, client, "/alpha/billing/credits", query)
	if err != nil {
		return nil, err
	}
	credits := billing.Get("credits")
	if !credits.IsObject() {
		return nil, usageview.ErrUpstreamUsageInvalidResponse
	}
	var monthly, purchased, free float64
	for field, target := range map[string]*float64{"monthlyCredits": &monthly, "purchasedCredits": &purchased, "freeCredits": &free} {
		if *target, err = amount(credits.Get(field)); err != nil {
			return nil, err
		}
	}
	plan, monthlyTier, err := billingPeriod(ctx, client, query, monthly)
	if err != nil {
		return nil, err
	}
	tiers := append(rollingWindows(billing.Get("windowLimits")), monthlyTier...)

	total := math.Round((monthly+purchased+free)*1e4) / 1e4
	usage := &usageview.UpstreamUsageInfo{}
	if len(tiers) > 0 {
		if usage, err = usageclient.PercentageUsageLimits("command_code", tiers); err != nil {
			return nil, err
		}
	}
	usage.Provider = "command_code"
	usage.Balances = []usageview.UpstreamUsageBalanceEntry{{Currency: "USD", Remaining: total}}
	if plan != "" {
		usage.Subscription = &usageview.UpstreamUsageSubscription{PlanName: plan, Remaining: &monthly}
	}
	if purchased > 0 || len(tiers) == 0 {
		usage.Mode, usage.Unit = "balance", "USD"
		usage.Balance = &usageview.UpstreamUsageAmount{Remaining: &total}
	}
	return usage, nil
}

// rollingWindows returns the five-hour and weekly windows of a limited plan.
func rollingWindows(limits gjson.Result) []usageview.PercentageQuotaWindow {
	if !limits.Get("limited").Bool() {
		return nil
	}
	var tiers []usageview.PercentageQuotaWindow
	for _, window := range []struct{ field, name string }{{"fiveHour", "5h"}, {"weekly", "7d"}} {
		node := limits.Get(window.field)
		used, usedErr := amount(node.Get("used"))
		limit, limitErr := amount(node.Get("cap"))
		if usedErr != nil || limitErr != nil || limit <= 0 {
			continue
		}
		tiers = append(tiers, usageview.PercentageQuotaWindow{
			Window: window.name, UsedPercent: percent(used, limit), ResetAt: usageclient.NormalizeResetTime(node.Get("resetAt").Value()),
		})
	}
	return tiers
}

// billingPeriod returns the plan name and the monthly window. The upstream
// reports only the remaining monthly credits, so the total is the period's
// usage plus that remainder. Authentication failures are returned; other
// failures leave the window out.
func billingPeriod(ctx context.Context, client *usageclient.Client, query url.Values, remaining float64) (string, []usageview.PercentageQuotaWindow, error) {
	optional := func(err error) error {
		if errors.Is(err, usageview.ErrUpstreamUsageAuthFailed) || ctx.Err() != nil {
			return err
		}
		return nil
	}
	subscription, err := alphaData(ctx, client, "/alpha/billing/subscriptions", query)
	if err != nil {
		return "", nil, optional(err)
	}
	plan := strings.TrimSpace(subscription.Get("data.planId").String())
	if name := planNames[plan]; name != "" {
		plan = name
	}
	since := strings.TrimSpace(subscription.Get("data.currentPeriodStart").String())
	if since == "" {
		return plan, nil, nil
	}
	period := url.Values{"since": {since}}
	if org := query.Get("orgId"); org != "" {
		period.Set("orgId", org)
	}
	summary, err := alphaData(ctx, client, "/alpha/usage/summary", period)
	if err != nil {
		return plan, nil, optional(err)
	}
	usedField := summary.Get("totalMonthlyCredits")
	if !usedField.Exists() || usedField.Type == gjson.Null {
		usedField = summary.Get("totalCost")
	}
	used, err := amount(usedField)
	if err != nil || used+remaining <= 0 {
		return plan, nil, nil
	}
	return plan, []usageview.PercentageQuotaWindow{{
		Window: "monthly", UsedPercent: percent(used, used+remaining),
		ResetAt: usageclient.NormalizeResetTime(subscription.Get("data.currentPeriodEnd").Value()),
	}}, nil
}

// percent returns used as a nonnegative percentage of limit with two decimals.
func percent(used, limit float64) float64 {
	return math.Round(max(used/limit*100, 0)*100) / 100
}

// amount reads a number or numeric string. A missing value is zero.
func amount(value gjson.Result) (float64, error) {
	if !value.Exists() || value.Type == gjson.Null {
		return 0, nil
	}
	number, ok := usageclient.ParseFloat64(value.Value())
	if !ok || !usageview.ValidFiniteNumber(number) {
		return 0, usageview.ErrUpstreamUsageInvalidResponse
	}
	return number, nil
}

// alphaData reads one account endpoint.
func alphaData(ctx context.Context, client *usageclient.Client, path string, query url.Values) (gjson.Result, error) {
	endpoint, err := usageclient.FixedUsageEndpoint(client.BaseURL, path, false)
	if err != nil {
		return gjson.Result{}, usageview.ErrUpstreamUsageConfigInvalid.WithCause(err)
	}
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	body, status, err := client.GetURL(ctx, endpoint, true)
	if err != nil {
		return gjson.Result{}, err
	}
	if err := usageclient.UpstreamUsageHTTPError(status, true); err != nil {
		return gjson.Result{}, err
	}
	if !gjson.ValidBytes(body) {
		return gjson.Result{}, usageview.ErrUpstreamUsageInvalidResponse
	}
	return gjson.ParseBytes(body), nil
}
