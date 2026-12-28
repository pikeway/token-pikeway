package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestClaudeUsageResponse_FableWindowDecoding decodes usage responses with and
// without the optional overage-included weekly window. The wire fields must
// retain supplied values and remain zero when the window is omitted.
func TestClaudeUsageResponse_FableWindowDecoding(t *testing.T) {
	t.Run("seven_day_overage_included", func(t *testing.T) {
		raw := `{
  "five_hour": {"utilization": 12.0, "resets_at": "2026-07-03T10:00:00Z"},
  "seven_day": {"utilization": 34.0, "resets_at": "2026-07-08T00:00:00Z"},
  "seven_day_overage_included": {"utilization": 56.0, "resets_at": "2026-07-08T03:00:00Z"}
}`
		var resp ClaudeUsageResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &resp))
		require.Equal(t, 56.0, resp.SevenDayOverageIncluded.Utilization)
		require.Equal(t, "2026-07-08T03:00:00Z", resp.SevenDayOverageIncluded.ResetsAt)
	})

	t.Run("absent", func(t *testing.T) {
		raw := `{"five_hour": {"utilization": 12.0, "resets_at": "2026-07-03T10:00:00Z"}}`
		var resp ClaudeUsageResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &resp))
		require.Zero(t, resp.SevenDayOverageIncluded.Utilization)
		require.Empty(t, resp.SevenDayOverageIncluded.ResetsAt)
	})
}

// TestClaudeUsageResponse_FableFromScopedLimits reads the weekly Fable quota
// from the limits list, ignores entries restricted to one surface, and tells an
// explicit zero from an unreported window.
func TestClaudeUsageResponse_FableFromScopedLimits(t *testing.T) {
	const entry = `{"kind":"weekly_scoped","group":"weekly","percent":0,"resets_at":"2026-12-31T00:00:00Z","scope":{"model":{"display_name":"Fable"},"surface":%s}}`
	var resp ClaudeUsageResponse
	require.NoError(t, json.Unmarshal([]byte(`{"five_hour":{"utilization":0,"resets_at":null},"seven_day":null,"limits":[`+strings.ReplaceAll(entry, "%s", "null")+`]}`), &resp))
	require.Equal(t, ClaudeUsageWindow{ResetsAt: "2026-12-31T00:00:00Z", Reported: true}, resp.FableWindow())
	require.True(t, resp.FiveHour.Reported)
	require.False(t, resp.SevenDay.Reported)

	resp = ClaudeUsageResponse{}
	require.NoError(t, json.Unmarshal([]byte(`{"limits":[`+strings.ReplaceAll(entry, "%s", `"chat"`)+`]}`), &resp))
	require.Empty(t, resp.FableWindow().ResetsAt)
}
