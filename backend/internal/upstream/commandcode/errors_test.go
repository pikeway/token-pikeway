package commandcode

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestClassifyLimit covers the documented messages and an ordinary rate limit.
func TestClassifyLimit(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       Limit
	}{
		{"window", `{"error":{"message":"You've reached your 5-hour usage limit. Resets in 2h 41m (3:00 PM)"}}`, Limit{Kind: LimitWindow, ResetAfter: 2*time.Hour + 41*time.Minute}},
		{"plain text window", `You've reached your weekly usage limit.`, Limit{Kind: LimitWindow}},
		{"implausible reset", `{"error":{"message":"usage limit. Resets in 40 days"}}`, Limit{Kind: LimitWindow}},
		{"model spending limit", `{"error":{"message":"You've reached the $10.00/mo spending limit your organization set for GLM-5. It resets in 3 days."}}`, Limit{Kind: LimitSpend, OneModel: true, ResetAfter: 72 * time.Hour}},
		{"member spending limit", `{"error":{"message":"You've reached the $10.00/mo spending limit your organization set for you. It resets in 3 days."}}`, Limit{Kind: LimitSpend, ResetAfter: 72 * time.Hour}},
		{"credits", `{"error":{"message":"You are out of credits"}}`, Limit{Kind: LimitCredits}},
		{"credits code", `{"error":{"code":"usage_exceeded","message":"stop"}}`, Limit{Kind: LimitCredits}},
		{"rate limit", `{"error":{"message":"Rate limit reached"}}`, Limit{}},
		{"echoed request text", `{"error":{"message":"Forbidden"},"request":"usage limit"}`, Limit{}},
	} {
		require.Equal(t, tc.want, ClassifyLimit([]byte(tc.body)), tc.name)
	}
}
