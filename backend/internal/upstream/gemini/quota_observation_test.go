package gemini

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParseGeminiRateLimitResetTime covers the delay forms Google sends. Without a
// parsed delay a key would stay in cooldown until the daily reset.
func TestParseGeminiRateLimitResetTime(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want int64 // whole seconds from now; -1 means nothing parsed
	}{
		"seconds":           {`{"error":{"message":"Please retry in 36.2s."}}`, 37},
		"milliseconds":      {`{"error":{"message":"Please retry in 850.5ms."}}`, 1},
		"compound":          {`{"error":{"message":"Please retry in 1m2s."}}`, 62},
		"retry info":        {`{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"39s"}]}}`, 39},
		"retry info capped": {`{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"9h"}]}}`, 900},
		"quota delay first": {`{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"39s"},{"metadata":{"quotaResetDelay":"5s"}}]}}`, 5},
		"quota reset":       {`{"error":{"message":"Individual quota reached. Resets in 1h19m6s."}}`, 4746},
		"localized reset":   {`[{"error":{"message":"Resource exhausted","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"8s"},{"@type":"type.googleapis.com/google.rpc.LocalizedMessage","message":"Your quota will reset in 5h30m."}]}}]`, 19800},
		"reset over retry":  {`{"error":{"message":"Resets in 2h.","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"8s"}]}}`, 7200},
		"not a duration":    {`{"error":{"message":"Quota resets in 2steps."}}`, -1},
		"no delay":          {`{"error":{"message":"Resource exhausted"}}`, -1},
	} {
		t.Run(name, func(t *testing.T) {
			got := ParseGeminiRateLimitResetTime([]byte(tc.body), nil)
			if tc.want < 0 {
				require.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			require.InDelta(t, tc.want, *got-time.Now().Unix(), 1)
		})
	}
}

// TestVertexFailureClassification separates failures of the shared pool and of the
// client's cache name from limits of the provider's own project.
func TestVertexFailureClassification(t *testing.T) {
	require.True(t, IsVertexSharedCapacity429([]byte(`{"error":{"status":"RESOURCE_EXHAUSTED","message":"Resource exhausted. Please try again later."}}`)))
	for _, body := range []string{
		`{"error":{"status":"RESOURCE_EXHAUSTED","message":"Quota exceeded: resource exhausted, try again later"}}`,
		`{"error":{"status":"RESOURCE_EXHAUSTED","message":"Resource exhausted, try again later","details":[{"reason":"x"}]}}`,
		`{"error":{"status":"RESOURCE_EXHAUSTED","message":"Provisioned throughput: resource exhausted, try again later"}}`,
		`{}`,
	} {
		require.False(t, IsVertexSharedCapacity429([]byte(body)), body)
	}

	missing := []byte(`{"error":{"code":403,"message":"CachedContent not found (or permission denied)"}}`)
	require.True(t, IsCachedContentNotFound(http.StatusForbidden, missing))
	require.False(t, IsCachedContentNotFound(http.StatusNotFound, missing))
	require.False(t, IsCachedContentNotFound(http.StatusForbidden, []byte(`{"error":{"message":"Permission denied"}}`)))
}
