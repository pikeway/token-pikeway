package cline

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream/internal/usageclient"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usagecontract"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// usage.go reads the two wallets behind one Cline API key: prepaid credits and
// the rolling windows of a ClinePass subscription. The account endpoints wrap
// their answer in {success, error, data}. A result never uses the balance mode,
// because an empty credit wallet must not pause ClinePass and free models.

// microCreditsPerUSD converts the balance endpoint's unit to US dollars.
const microCreditsPerUSD = 1e6

// passWindows maps upstream window types to shared window names.
var passWindows = map[string]string{"five_hour": "5h", "weekly": "7d", "monthly": "monthly"}

// UsageAdapter queries the Cline account endpoints.
type UsageAdapter struct{}

// Name returns the registry identifier for Cline usage queries.
func (*UsageAdapter) Name() string { return usageview.UpstreamUsageAdapterCline }

// Query returns the ClinePass windows and the credit balance. An account
// without a subscription reports only its credits. A failed balance query is
// ignored when windows are known.
func (*UsageAdapter) Query(ctx context.Context, input *usagecontract.Request) (*usageview.UpstreamUsageInfo, error) {
	client := usageclient.New(input)
	tiers, err := passUsage(ctx, client)
	if err != nil {
		return nil, err
	}
	balance, balanceErr := creditBalance(ctx, client)
	if len(tiers) == 0 {
		if balanceErr != nil {
			return nil, balanceErr
		}
		return &usageview.UpstreamUsageInfo{Provider: "cline", Mode: "quota", Unit: "USD", Balance: &usageview.UpstreamUsageAmount{Remaining: &balance}}, nil
	}
	usage, err := usageclient.PercentageUsageLimits("cline", tiers)
	if err != nil {
		return nil, err
	}
	if balanceErr == nil {
		usage.Balances = []usageview.UpstreamUsageBalanceEntry{{Currency: "USD", Remaining: balance}}
	}
	return usage, nil
}

// passUsage returns the ClinePass windows; no subscription returns none.
func passUsage(ctx context.Context, client *usageclient.Client) ([]usageview.PercentageQuotaWindow, error) {
	data, status, err := accountData(ctx, client, "/api/v1/users/me/plan/usage-limits")
	if status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	limits := data.Get("limits")
	if !limits.IsArray() {
		return nil, usageview.ErrUpstreamUsageInvalidResponse
	}
	var tiers []usageview.PercentageQuotaWindow
	for _, item := range limits.Array() {
		window := passWindows[strings.ToLower(strings.TrimSpace(item.Get("type").String()))]
		used := item.Get("percentUsed")
		if window == "" || used.Type != gjson.Number || used.Float() < 0 {
			continue
		}
		tier := usageview.PercentageQuotaWindow{Window: window, UsedPercent: used.Float()}
		// A window that has not started has no reset time.
		if reset, err := time.Parse(time.RFC3339, strings.TrimSpace(item.Get("resetsAt").String())); err == nil {
			tier.ResetAt = reset.UTC().Format(time.RFC3339)
		}
		tiers = append(tiers, tier)
	}
	return tiers, nil
}

// creditBalance returns the prepaid credits in US dollars with four decimals,
// the precision Cline displays.
func creditBalance(ctx context.Context, client *usageclient.Client) (float64, error) {
	me, _, err := accountData(ctx, client, "/api/v1/users/me")
	if err != nil {
		return 0, err
	}
	id := strings.TrimSpace(me.Get("id").String())
	if id == "" {
		return 0, usageview.ErrUpstreamUsageInvalidResponse
	}
	data, _, err := accountData(ctx, client, "/api/v1/users/"+url.PathEscape(id)+"/balance")
	if err != nil {
		return 0, err
	}
	credits, ok := usageclient.ParseFloat64(data.Get("balance").Value())
	if !ok || !usageview.ValidFiniteNumber(credits) {
		return 0, usageview.ErrUpstreamUsageInvalidResponse
	}
	return math.Round(credits/microCreditsPerUSD*1e4) / 1e4, nil
}

// accountData reads one account endpoint and removes its envelope. path is
// already escaped.
func accountData(ctx context.Context, client *usageclient.Client, path string) (gjson.Result, int, error) {
	root, err := usageclient.FixedUsageEndpoint(client.BaseURL, "/", false)
	if err != nil {
		return gjson.Result{}, 0, usageview.ErrUpstreamUsageConfigInvalid.WithCause(err)
	}
	body, status, err := client.GetURL(ctx, root+path, true)
	if err != nil {
		return gjson.Result{}, status, err
	}
	if err := usageclient.UpstreamUsageHTTPError(status, true); err != nil {
		return gjson.Result{}, status, err
	}
	parsed := gjson.ParseBytes(body)
	if !gjson.ValidBytes(body) || !parsed.IsObject() {
		return gjson.Result{}, status, usageview.ErrUpstreamUsageInvalidResponse
	}
	if success := parsed.Get("success"); success.Exists() {
		if !success.Bool() {
			return gjson.Result{}, status, usageview.ErrUpstreamUsageInvalidResponse
		}
		return parsed.Get("data"), status, nil
	}
	return parsed, status, nil
}
