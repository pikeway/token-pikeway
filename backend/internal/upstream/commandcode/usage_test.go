package commandcode

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/upstream/usagecontract"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// query runs the adapter against fixed bodies and returns the requested URLs.
func query(t *testing.T, bodies map[string]string) (*usageview.UpstreamUsageInfo, []string, error) {
	t.Helper()
	var urls []string
	usage, err := (&UsageAdapter{}).Query(context.Background(), &usagecontract.Request{
		BaseURL: "https://api.commandcode.ai/provider/v1", APIKey: "key",
		Context:      func(ctx context.Context) context.Context { return ctx },
		ApplyHeaders: func(http.Header) {},
		Do: func(req *http.Request) (*http.Response, error) {
			urls = append(urls, req.URL.RequestURI())
			body, ok := bodies[req.URL.Path]
			status := http.StatusOK
			if !ok {
				status = http.StatusInternalServerError
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		},
	})
	return usage, urls, err
}

// TestUsageQuery covers a plan, purchased credits, an organization, and partial
// answers.
func TestUsageQuery(t *testing.T) {
	const windows = `"windowLimits":{"limited":true,"fiveHour":{"used":"5","cap":10,"resetAt":1798800000000},"weekly":{"used":10,"cap":10}}`
	bodies := map[string]string{
		"/alpha/whoami":                `{"user":{},"org":null}`,
		"/alpha/billing/credits":       `{"credits":{"monthlyCredits":30,"purchasedCredits":0,"freeCredits":1},` + windows + `}`,
		"/alpha/billing/subscriptions": `{"data":{"planId":"individual-pro","currentPeriodStart":"2027-01-01T00:00:00Z","currentPeriodEnd":"2027-02-01T00:00:00Z"}}`,
		"/alpha/usage/summary":         `{"totalCost":99,"totalMonthlyCredits":10}`,
	}
	usage, urls, err := query(t, bodies)
	require.NoError(t, err)
	require.NoError(t, usageview.ValidateNormalizedUsage(usage))
	require.Equal(t, "limits", usage.Mode)
	require.Len(t, usage.Limits, 3)
	require.InDelta(t, 50, *usage.Limits[0].Used, 1e-9)
	require.NotNil(t, usage.Limits[0].ResetAt)
	require.InDelta(t, 100, *usage.Limits[1].Used, 1e-9)
	require.Equal(t, "monthly", usage.Limits[2].Name)
	require.InDelta(t, 25, *usage.Limits[2].Used, 1e-9)
	require.Equal(t, "Pro", usage.Subscription.PlanName)
	require.InDelta(t, 31, usage.Balances[0].Remaining, 1e-9)
	require.NotContains(t, strings.Join(urls, " "), "orgId")

	// Purchased credits make the windows informational.
	bodies["/alpha/whoami"] = `{"org":{"id":"o1"}}`
	bodies["/alpha/billing/credits"] = `{"credits":{"monthlyCredits":0,"purchasedCredits":5,"freeCredits":0},` + windows + `}`
	delete(bodies, "/alpha/usage/summary")
	usage, urls, err = query(t, bodies)
	require.NoError(t, err)
	require.NoError(t, usageview.ValidateNormalizedUsage(usage))
	require.Equal(t, "balance", usage.Mode)
	require.InDelta(t, 5, *usage.Balance.Remaining, 1e-9)
	require.Len(t, usage.Limits, 2)
	require.Contains(t, urls[1], "orgId=o1")
	require.Contains(t, urls[3], "since=2027")

	delete(bodies, "/alpha/whoami")
	_, _, err = query(t, bodies)
	require.Error(t, err)
}
