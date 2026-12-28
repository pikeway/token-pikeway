package kimi

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// Two coding-limit details in one response must produce one five-hour
// observation, followed by the weekly observation. The fixtures check the
// selected percentages and reset strings, plus the zero-utilization result when
// the selected limit is zero.

// TestParseKimiUsageTiers supplies two detail entries and weekly usage with
// different percentages. It checks that the first detail determines the
// five-hour value and reset, while usage determines the weekly observation.
func TestParseKimiUsageTiers(t *testing.T) {
	t.Parallel()
	body := []byte(`{
		"limits": [
			{"name": "5h", "detail": {"limit": 1000, "remaining": 600, "resetTime": "2026-08-14T15:00:00Z"}},
			{"name": "ignored-second-detail", "detail": {"limit": 999, "remaining": 0, "resetTime": "2026-08-14T20:00:00Z"}}
		],
		"usage": {"limit": 10000, "remaining": 4000, "resetTime": "2026-08-18T00:00:00Z"}
	}`)
	tiers := ParseKimiUsageTiers(body)
	require.Len(t, tiers, 2)
	require.Equal(t, "5h", tiers[0].Window)
	// Use a small absolute tolerance for floating-point percentage
	// arithmetic.
	require.InDelta(t, 40.0, tiers[0].UsedPercent, 1e-9)
	require.Equal(t, "2026-08-14T15:00:00Z", tiers[0].ResetAt)
	require.Equal(t, "7d", tiers[1].Window)
	// Compare the weekly percentage using the same floating-point
	// tolerance.
	require.InDelta(t, 60.0, tiers[1].UsedPercent, 1e-9)
	require.Equal(t, "2026-08-18T00:00:00Z", tiers[1].ResetAt)
}

// TestParseKimiUsageTiers_Shapes covers the ratio plans and rejects malformed
// windows, which would otherwise show an exhausted account as unused.
func TestParseKimiUsageTiers_Shapes(t *testing.T) {
	t.Parallel()
	type window = usageview.PercentageQuotaWindow
	for _, tt := range []struct {
		body string
		want []window
	}{
		{`{"usages":{"limit_5h":{"used_ratio":0.25,"reset_time":"2026-11-13T15:00:00Z"},"limit_month_total":{"used_ratio":0.5,"reset_time":"2026-11-26T00:00:00Z"},"limit_month_code":{"used_ratio":0.75,"reset_time":"2026-11-20T00:00:00Z"}}}`,
			[]window{{Window: "5h", UsedPercent: 25, ResetAt: "2026-11-13T15:00:00Z"}, {Window: "monthly", UsedPercent: 75, ResetAt: "2026-11-26T00:00:00Z"}}},
		{`{"usage":{"limit":10,"remaining":0},"usages":{"limit_7d":{"used_ratio":1}}}`, []window{{Window: "7d", UsedPercent: 100}}},
		{`{"usages":{"limit_month_code":{"used_ratio":0}}}`, []window{{Window: "monthly"}}},
		{`{"limits":[{"detail":{}},{"detail":{"limit":4,"remaining":1}}]}`, []window{{Window: "5h", UsedPercent: 75}}},
		{`{"limits":[{"detail":{"limit":0,"remaining":0}}],"usage":{"limit":5}}`, nil},
		{`{"usages":{"limit_5h":{"used_ratio":65},"limit_7d":{"used_ratio":"NaN"}}}`, nil},
	} {
		require.Equal(t, tt.want, ParseKimiUsageTiers([]byte(tt.body)), tt.body)
	}
}
