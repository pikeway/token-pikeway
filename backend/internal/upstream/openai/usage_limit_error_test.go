package openai

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParseOpenAIRateLimitResetTime_OpenCodeGoUsageLimit supplies day, hour,
// and combined-hour/minute readable resets. It bounds each returned Unix
// timestamp by clocks measured before and after parsing, accounting for second
// precision.
func TestParseOpenAIRateLimitResetTime_OpenCodeGoUsageLimit(t *testing.T) {
	tests := []struct {
		name string        // readable reset case description
		body string        // typed limit error fixture
		want time.Duration // expected relative reset duration
	}{
		{
			name: "days",
			body: `{"type":"error","error":{"type":"GoUsageLimitError","message":"Weekly usage limit reached. Resets in 2 days."}}`,
			want: 48 * time.Hour,
		},
		{
			name: "hours",
			body: `{"type":"error","error":{"type":"GoUsageLimitError","message":"Weekly usage limit reached. Resets in 18 hours."}}`,
			want: 18 * time.Hour,
		},
		{
			name: "hours and minutes",
			body: `{"type":"error","error":{"type":"GoUsageLimitError","message":"5-hour usage limit reached. Resets in 4hr 59min."}}`,
			want: 4*time.Hour + 59*time.Minute,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := time.Now()
			resetAt := ParseUsageLimitResetTime([]byte(tt.body), time.Now)
			after := time.Now()

			require.NotNil(t, resetAt)
			actual := time.Unix(*resetAt, 0)
			require.False(t, actual.Before(before.Add(tt.want).Truncate(time.Second)))
			require.False(t, actual.After(after.Add(tt.want)))
		})
	}
}

// TestParseOpenAIRateLimitResetTime_DoesNotParseUnknownErrorMessage supplies
// reset wording under an unsupported error type. Parsing must return nil,
// preventing message text alone from creating quota-reset evidence.
func TestParseOpenAIRateLimitResetTime_DoesNotParseUnknownErrorMessage(t *testing.T) {
	body := []byte(`{"error":{"type":"rate_limit_error","message":"Resets in 2 days."}}`)

	require.Nil(t, ParseUsageLimitResetTime(body, time.Now))
}

// TestSharedSubscriptionLimitReset covers the places where OpenAI reports the
// limit and the reset that each one yields. A stale reset yields none.
func TestSharedSubscriptionLimitReset(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	later := now.Add(time.Hour).Unix()
	fields := `"type":"invalid_request_error","code":"subscription_sharing_usage_limit_exceeded"`
	for _, tc := range []struct {
		name  string
		body  string
		limit bool
		want  *int64
	}{
		{"absolute", `{"error":{` + fields + `,"resets_at":1800003600}}`, true, &later},
		{"relative", `{"error":{` + fields + `,"resets_in_seconds":3600}}`, true, &later},
		{"stale absolute with relative", `{"error":{` + fields + `,"resets_at":1700000000,"resets_in_seconds":3600}}`, true, &later},
		{"failed response", `{"type":"response.failed","response":{"error":{` + fields + `,"resets_at":1800003600}}}`, true, &later},
		{"flat event", `{"type":"error","code":" Subscription_Sharing_Usage_Limit_Exceeded ","resets_in_seconds":3600}`, true, &later},
		{"stale", `{"error":{` + fields + `,"resets_at":1700000000}}`, true, nil},
		{"no reset", `{"error":{` + fields + `}}`, true, nil},
		{"message only", `{"error":{"type":"invalid_request_error","message":"subscription_sharing_usage_limit_exceeded","resets_at":1800003600}}`, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			require.Equal(t, tc.want, ParseUsageLimitResetTime(body, func() time.Time { return now }))
			require.Equal(t, tc.limit, IsUsageLimitReachedError(body))
			status := ClassifyStreamFailure([]byte(`{"status":400,`+tc.body[1:]), "").Status
			if tc.limit {
				require.Equal(t, 429, status)
			} else {
				require.Equal(t, 400, status)
			}
		})
	}
}
