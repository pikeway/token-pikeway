package cline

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

// answers returns a usage request served from path to body; other paths are 404.
func answers(bodies map[string]string) *usagecontract.Request {
	return &usagecontract.Request{
		BaseURL: "https://api.cline.bot/api/v1", APIKey: "key",
		Context:      func(ctx context.Context) context.Context { return ctx },
		ApplyHeaders: func(http.Header) {},
		Do: func(req *http.Request) (*http.Response, error) {
			body, ok := bodies[req.URL.Path]
			status := http.StatusOK
			if !ok || req.Header.Get("Authorization") != "Bearer key" {
				status = http.StatusNotFound
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		},
	}
}

// TestUsageQuery reads both wallets, credits alone, and incomplete answers.
func TestUsageQuery(t *testing.T) {
	limits := `{"success":true,"data":{"limits":[{"type":"five_hour","percentUsed":12.5},{"type":"weekly","percentUsed":100,"resetsAt":"2027-01-08T00:00:00.123Z"},{"type":"other","percentUsed":1}]}}`
	me, balance := `{"success":true,"data":{"id":"usr 1"}}`, `{"success":true,"data":{"balance":12345678}}`
	adapter := &UsageAdapter{}

	usage, err := adapter.Query(context.Background(), answers(map[string]string{
		"/api/v1/users/me/plan/usage-limits": limits, "/api/v1/users/me": me, "/api/v1/users/usr 1/balance": balance,
	}))
	require.NoError(t, err)
	require.NoError(t, usageview.ValidateNormalizedUsage(usage))
	require.Equal(t, "limits", usage.Mode)
	require.Len(t, usage.Limits, 2)
	require.Equal(t, "5h", usage.Limits[0].Name)
	require.Nil(t, usage.Limits[0].ResetAt)
	require.Equal(t, "7d", usage.Limits[1].Name)
	require.NotNil(t, usage.Limits[1].ResetAt)
	require.InDelta(t, 12.3457, usage.Balances[0].Remaining, 1e-9)

	// Without a subscription only the credits remain, in a mode that never pauses.
	usage, err = adapter.Query(context.Background(), answers(map[string]string{"/api/v1/users/me": me, "/api/v1/users/usr 1/balance": balance}))
	require.NoError(t, err)
	require.NoError(t, usageview.ValidateNormalizedUsage(usage))
	require.Equal(t, "quota", usage.Mode)

	usage, err = adapter.Query(context.Background(), answers(map[string]string{"/api/v1/users/me/plan/usage-limits": limits}))
	require.NoError(t, err)
	require.Empty(t, usage.Balances)

	_, err = adapter.Query(context.Background(), answers(map[string]string{"/api/v1/users/me/plan/usage-limits": `{"success":false,"error":"no"}`}))
	require.ErrorIs(t, err, usageview.ErrUpstreamUsageInvalidResponse)
}
