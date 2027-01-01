package anthropic

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

// TestSelectRateLimitReset covers which header decides the provider-wide
// cooldown of a 429 and whether it ends a quota window. The five-hour reset is
// retained separately whenever a window decides.
func TestSelectRateLimitReset(t *testing.T) {
	now := time.Unix(1770980000, 0)
	const prefix = "anthropic-ratelimit-unified-"
	unix := func(after time.Duration) string { return strconv.FormatInt(now.Add(after).Unix(), 10) }
	reset5h, reset7d := unix(3*time.Hour), unix(90*time.Hour)
	tests := []struct {
		name     string
		headers  map[string]string
		want     time.Duration // offset from now; zero expects no reset
		window   bool          // whether a quota window decides
		fiveHour bool          // whether the five-hour reset is retained
	}{
		{"no headers", nil, 0, false, false},
		{"session window exhausted", map[string]string{prefix + "5h-utilization": "1.02", prefix + "5h-reset": reset5h, prefix + "7d-utilization": "0.32", prefix + "7d-reset": reset7d}, 3 * time.Hour, true, true},
		{"session window exactly full", map[string]string{prefix + "5h-utilization": "1.0", prefix + "5h-reset": reset5h}, 3 * time.Hour, true, true},
		{"session threshold surpassed", map[string]string{prefix + "5h-surpassed-threshold": "true", prefix + "5h-reset": reset5h, prefix + "7d-surpassed-threshold": "false", prefix + "7d-reset": reset7d}, 3 * time.Hour, true, true},
		{"weekly window exhausted", map[string]string{prefix + "5h-utilization": "0.50", prefix + "5h-reset": reset5h, prefix + "7d-utilization": "1.05", prefix + "7d-reset": reset7d}, 90 * time.Hour, true, true},
		{"weekly window rejected by status", map[string]string{prefix + "7d-status": "Rejected", prefix + "7d-reset": reset7d}, 90 * time.Hour, true, false},
		{"both windows exhausted", map[string]string{prefix + "5h-utilization": "1.10", prefix + "5h-reset": reset5h, prefix + "7d-utilization": "1.02", prefix + "7d-reset": reset7d}, 90 * time.Hour, true, true},
		{"both windows have quota", map[string]string{prefix + "5h-utilization": "0.95", prefix + "5h-reset": reset5h, prefix + "7d-utilization": "0.80", prefix + "7d-reset": reset7d, prefix + "reset": reset5h}, 0, false, false},
		{"both windows have quota and Retry-After", map[string]string{"Retry-After": "20", prefix + "5h-utilization": "0.95", prefix + "5h-reset": reset5h, prefix + "7d-utilization": "0.80", prefix + "7d-reset": reset7d}, 20 * time.Second, false, false},
		{"one window without evidence", map[string]string{prefix + "5h-utilization": "0.40", prefix + "5h-reset": reset5h, prefix + "7d-reset": reset7d}, 3 * time.Hour, true, true},
		{"malformed utilization is no evidence of quota", map[string]string{prefix + "5h-utilization": "full", prefix + "5h-reset": reset5h}, 3 * time.Hour, true, true},
		{"aggregate reset alone", map[string]string{prefix + "reset": reset5h}, 3 * time.Hour, true, false},
		{"aggregate reset beyond every window", map[string]string{prefix + "reset": unix(20 * 24 * time.Hour)}, 0, false, false},
		{"malformed aggregate reset", map[string]string{prefix + "reset": "tomorrow"}, 0, false, false},
		{"Retry-After beyond every window", map[string]string{"Retry-After": "1728000"}, 0, false, false},
		{"model-specific rejection with healthy shared windows", map[string]string{prefix + "status": "rejected", prefix + "7d_oi-status": "rejected", prefix + "5h-status": "allowed", prefix + "7d-status": "allowed", prefix + "reset": reset7d, "Retry-After": "324000"}, 0, false, false},
		{"overage claim with an exhausted session window", map[string]string{prefix + "status": "rejected", prefix + "representative-claim": "overage", prefix + "5h-status": "rejected", prefix + "5h-reset": reset5h, prefix + "reset": reset7d, prefix + "overage-reset": reset7d}, 3 * time.Hour, true, true},
		{"overage billing reset with unusable window evidence", map[string]string{prefix + "status": "rejected", prefix + "representative-claim": "overage", prefix + "5h-status": "unknown", prefix + "reset": reset7d, prefix + "overage-reset": reset7d, "Retry-After": "60"}, time.Minute, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			for name, value := range tc.headers {
				headers.Set(name, value)
			}
			got := SelectRateLimitReset(headers, now)
			if tc.want == 0 {
				if got != nil {
					t.Fatalf("expected no reset, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected a reset")
			}
			if !got.ResetAt.Equal(now.Add(tc.want)) || got.QuotaWindow != tc.window {
				t.Fatalf("got reset in %v (window %v), want %v (window %v)", got.ResetAt.Sub(now), got.QuotaWindow, tc.want, tc.window)
			}
			if (got.FiveHourReset != nil) != tc.fiveHour {
				t.Fatalf("five-hour reset = %v, want present=%v", got.FiveHourReset, tc.fiveHour)
			}
		})
	}
}

// TestIsAnthropicWindowExceeded covers utilization around full capacity,
// threshold flags, case variation, and absent Headers. The parser reports the
// expected exhaustion decision for each listed window signal.
func TestIsAnthropicWindowExceeded(t *testing.T) {
	tests := []struct {
		name     string      // case display name
		headers  http.Header // input quota Headers
		window   string      // parsed window label
		expected bool        // expected comparison result
	}{
		{
			name:     "utilization above 1.0",
			headers:  makeHeader("anthropic-ratelimit-unified-5h-utilization", "1.02"),
			window:   "5h",
			expected: true,
		},
		{
			name:     "utilization exactly 1.0",
			headers:  makeHeader("anthropic-ratelimit-unified-5h-utilization", "1.0"),
			window:   "5h",
			expected: true,
		},
		{
			name:     "utilization below 1.0",
			headers:  makeHeader("anthropic-ratelimit-unified-5h-utilization", "0.99"),
			window:   "5h",
			expected: false,
		},
		{
			name:     "surpassed-threshold true",
			headers:  makeHeader("anthropic-ratelimit-unified-7d-surpassed-threshold", "true"),
			window:   "7d",
			expected: true,
		},
		{
			name:     "surpassed-threshold True (case insensitive)",
			headers:  makeHeader("anthropic-ratelimit-unified-7d-surpassed-threshold", "True"),
			window:   "7d",
			expected: true,
		},
		{
			name:     "surpassed-threshold false",
			headers:  makeHeader("anthropic-ratelimit-unified-7d-surpassed-threshold", "false"),
			window:   "7d",
			expected: false,
		},
		{
			name:     "no headers",
			headers:  http.Header{},
			window:   "5h",
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isWindowExceeded(tc.headers, tc.window)
			if got != tc.expected {
				t.Errorf("expected %v, got %v", tc.expected, got)
			}
		})
	}
}

// TestSelectAnthropicFableWindowLimit_RejectedStatus supplies rejected Fable
// weekly status with a future reset. The selected limit carries that exact
// endpoint and the Fable-specific persistence reason.
func TestSelectAnthropicFableWindowLimit_RejectedStatus(t *testing.T) {
	now := time.Now()
	reset := now.Add(80 * time.Hour).Truncate(time.Second)

	headers := http.Header{}
	headers.Set("anthropic-ratelimit-unified-7d_oi-status", "rejected")
	headers.Set("anthropic-ratelimit-unified-7d_oi-utilization", "1.0")
	headers.Set("anthropic-ratelimit-unified-7d_oi-surpassed-threshold", "1.0")
	headers.Set("anthropic-ratelimit-unified-7d_oi-reset", strconv.FormatInt(reset.Unix(), 10))

	limit := SelectFableWindowLimit(headers, now)
	if limit == nil {
		t.Fatal("expected non-nil limit")
	}
	if !limit.ResetAt.Equal(reset) {
		t.Errorf("expected resetAt=%v, got %v", reset, limit.ResetAt)
	}
	if limit.Reason != FableWindowReason {
		t.Errorf("expected reason=%q, got %q", FableWindowReason, limit.Reason)
	}
}

// TestSelectAnthropicFableWindowLimit_UtilizationOnly supplies full Fable
// utilization with a usable reset and no status Header. The limit is still
// selected, demonstrating exhaustion from the numeric signal alone.
func TestSelectAnthropicFableWindowLimit_UtilizationOnly(t *testing.T) {
	// Full utilization indicates exhaustion even without a status header.
	now := time.Now()
	reset := now.Add(3 * 24 * time.Hour).Truncate(time.Second)

	headers := http.Header{}
	headers.Set("anthropic-ratelimit-unified-7d_oi-utilization", "1.0")
	headers.Set("anthropic-ratelimit-unified-7d_oi-reset", strconv.FormatInt(reset.Unix(), 10))

	limit := SelectFableWindowLimit(headers, now)
	if limit == nil {
		t.Fatal("expected non-nil limit")
	}
	if !limit.ResetAt.Equal(reset) {
		t.Errorf("expected resetAt=%v, got %v", reset, limit.ResetAt)
	}
}

// TestSelectAnthropicFableWindowLimit_AllowedReturnsNil supplies allowed Fable
// status, partial utilization, and a future reset. Selection returns nil
// because the window has a deadline but lacks an exhaustion signal.
func TestSelectAnthropicFableWindowLimit_AllowedReturnsNil(t *testing.T) {
	now := time.Now()
	headers := http.Header{}
	headers.Set("anthropic-ratelimit-unified-7d_oi-status", "allowed")
	headers.Set("anthropic-ratelimit-unified-7d_oi-utilization", "0.56")
	headers.Set("anthropic-ratelimit-unified-7d_oi-reset", strconv.FormatInt(now.Add(80*time.Hour).Unix(), 10))

	if limit := SelectFableWindowLimit(headers, now); limit != nil {
		t.Errorf("expected nil limit for allowed window, got %+v", limit)
	}
}

// TestSelectAnthropicFableWindowLimit_NoHeadersReturnsNil passes an empty
// Header map to Fable window selection. It returns nil, so absent window
// signals cannot synthesize a model-specific quota observation.
func TestSelectAnthropicFableWindowLimit_NoHeadersReturnsNil(t *testing.T) {
	if limit := SelectFableWindowLimit(http.Header{}, time.Now()); limit != nil {
		t.Errorf("expected nil limit for empty headers, got %+v", limit)
	}
}

// TestSelectAnthropicFableWindowLimit_FallsBackToAggregateReset supplies
// rejected Fable status and a future aggregate reset without its dedicated
// reset. Selection uses the aggregate endpoint and returns a model-specific
// limit.
func TestSelectAnthropicFableWindowLimit_FallsBackToAggregateReset(t *testing.T) {
	// A missing 7d_oi reset uses the aggregate reset header.
	now := time.Now()
	reset := now.Add(80 * time.Hour).Truncate(time.Second)

	headers := http.Header{}
	headers.Set("anthropic-ratelimit-unified-7d_oi-status", "rejected")
	headers.Set("anthropic-ratelimit-unified-reset", strconv.FormatInt(reset.Unix(), 10))

	limit := SelectFableWindowLimit(headers, now)
	if limit == nil {
		t.Fatal("expected non-nil limit via aggregate reset fallback")
	}
	if !limit.ResetAt.Equal(reset) {
		t.Errorf("expected resetAt=%v, got %v", reset, limit.ResetAt)
	}
}

// TestSelectAnthropicFableWindowLimit_RejectedWithoutAnyResetReturnsNil
// supplies rejected Fable status with no reset values. Selection returns nil
// because exhaustion alone cannot supply a usable endpoint for a quota limit.
func TestSelectAnthropicFableWindowLimit_RejectedWithoutAnyResetReturnsNil(t *testing.T) {
	headers := http.Header{}
	headers.Set("anthropic-ratelimit-unified-7d_oi-status", "rejected")

	if limit := SelectFableWindowLimit(headers, time.Now()); limit != nil {
		t.Errorf("expected nil limit when no reset time available, got %+v", limit)
	}
}

// TestParseAnthropicAggregateReset covers future seconds and milliseconds
// alongside empty, malformed, past, and distant timestamps. Valid future inputs
// resolve to the expected second-precision time, while invalid horizons fail.
func TestParseAnthropicAggregateReset(t *testing.T) {
	now := time.Now()
	future := now.Add(80 * time.Hour).Truncate(time.Second)

	tests := []struct {
		name   string    // case display name
		value  string    // candidate reset timestamp
		want   time.Time // expected comparison value
		wantOK bool      // expected timestamp acceptance
	}{
		{"valid seconds", strconv.FormatInt(future.Unix(), 10), future, true},
		{"valid milliseconds", strconv.FormatInt(future.UnixMilli(), 10), future, true},
		{"empty", "", time.Time{}, false},
		{"garbage", "abc", time.Time{}, false},
		{"in the past", strconv.FormatInt(now.Add(-time.Hour).Unix(), 10), time.Time{}, false},
		{"too far in the future", strconv.FormatInt(now.Add(30*24*time.Hour).Unix(), 10), time.Time{}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.value != "" {
				headers.Set("anthropic-ratelimit-unified-reset", tc.value)
			}
			got, ok := parseAggregateReset(headers, now)
			if ok != tc.wantOK {
				t.Fatalf("expected ok=%v, got %v", tc.wantOK, ok)
			}
			if ok && !got.Equal(tc.want) {
				t.Errorf("expected %v, got %v", tc.want, got)
			}
		})
	}
}

// TestIsAnthropicWindowRejected supplies mixed-case rejected Fable status,
// allowed five-hour status, and no weekly status. Each window reports rejection
// according to its own status Header.
func TestIsAnthropicWindowRejected(t *testing.T) {
	headers := http.Header{}
	headers.Set("anthropic-ratelimit-unified-7d_oi-status", "Rejected")
	headers.Set("anthropic-ratelimit-unified-5h-status", "allowed")

	if !isWindowRejected(headers, "7d_oi") {
		t.Error("expected 7d_oi to be rejected (case insensitive)")
	}
	if isWindowRejected(headers, "5h") {
		t.Error("expected 5h not rejected")
	}
	if isWindowRejected(headers, "7d") {
		t.Error("expected missing 7d status not rejected")
	}
}

// makeHeader returns one canonical Header entry with the supplied value.
func makeHeader(key, value string) http.Header {
	h := http.Header{}
	h.Set(key, value)
	return h
}
