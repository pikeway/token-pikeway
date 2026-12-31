package cline

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestClassifyLimit covers every recognized limit and text that must not count.
func TestClassifyLimit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   Limit
	}{
		{"credits code", 429, `{"error":{"code":"insufficient_credits"}}`, Limit{Kind: LimitCredits}},
		{"payment required without details", 402, `oops`, Limit{Kind: LimitCredits}},
		{"nested spend limit", 429, `{"error":{"details":{"code":"SPEND_LIMIT_EXCEEDED"}}}`, Limit{Kind: LimitSpend}},
		{"inference cap", 429, `{"error":{"code":"INFERENCE_CAP_ERROR"}}`, Limit{Kind: LimitInferenceCap, Window: "5h"}},
		{"weekly pass window", 429, `{"error":{"message":"You have reached your weekly ClinePass limit. Please try again later."}}`, Limit{Kind: LimitPass, Window: "7d"}},
		{"monthly pass window", 429, `{"error":{"message":"You have reached your monthly ClinePass limit. Please try again later."}}`, Limit{Kind: LimitPass, Window: "monthly"}},
		{"no subscription", 403, `{"error":{"message":"the user is not subscribed to required model plan"}}`, Limit{Kind: LimitPassUnavailable}},
		{"free model", 429, `{"error":{"message":"Free limit reached on model x. Try again in 3h 20m."}}`, Limit{Kind: LimitFreeModel, ResetAfter: 3*time.Hour + 20*time.Minute}},
		{"free model with an implausible reset", 429, `{"error":{"message":"Free limit reached on model x. Try again in 9 days."}}`, Limit{Kind: LimitFreeModel}},
		{"plain rate limit", 429, `{"error":{"message":"slow down"}}`, Limit{}},
		{"echoed request text", 429, `{"error":{"message":"slow down","metadata":{"raw":"insufficient_credits"}}}`, Limit{}},
	} {
		require.Equal(t, tc.want, ClassifyLimit(tc.status, []byte(tc.body)), tc.name)
	}
}
