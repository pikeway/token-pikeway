package modelcatalog

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// time_condition_test.go checks recurring price conditions against the instants
// that decide a surcharge.

// deepSeekPeak is the directory's peak-hour condition for the DeepSeek API.
const deepSeekPeak = `{"utc_days":{"in":["mon","tue","wed","thu","fri"]},"any":[
	{"all":[{"utc_hours":{"gte":"01:00"}},{"utc_hours":{"lt":"04:00"}}]},
	{"all":[{"utc_hours":{"gte":"06:00"}},{"utc_hours":{"lt":"10:00"}}]}],
	"not":{"holiday":{"equals":"CN"}}}`

// DeepSeek doubles its price on working-day mornings and afternoons in Beijing.
// Range starts are included and ends are not, and a public holiday is off-peak
// even when it falls on a weekday.
func TestTimeConditionMatchesDeepSeekPeakHours(t *testing.T) {
	var when map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(deepSeekPeak), &when))
	row, supported := projectV2PriceCondition(when, "deepseek")
	require.True(t, supported)
	require.Empty(t, row.Tier)

	for instant, peak := range map[string]bool{
		"2026-12-30T00:59:59Z":      false,
		"2026-12-30T01:00:00Z":      true,
		"2026-12-30T03:59:59Z":      true,
		"2026-12-30T04:00:00Z":      false,
		"2026-12-30T06:00:00Z":      true,
		"2026-12-30T10:00:00Z":      false,
		"2026-12-30T09:30:00+08:00": true,
		"2027-01-01T02:00:00Z":      false, // Friday, New Year's Day
		"2027-02-08T02:00:00Z":      false, // Monday, Spring Festival
		"2027-01-31T02:00:00Z":      false, // Sunday, make-up working day
		"2027-01-04T02:00:00Z":      true,
	} {
		at, err := time.Parse(time.RFC3339, instant)
		require.NoError(t, err)
		require.Equal(t, peak, row.Recurring.Matches(at), instant)
	}
	require.False(t, row.Recurring.Matches(time.Time{}))
}

// A condition with any part the compiler does not understand stays inactive.
// Applying only the understood part would charge requests the rule excludes.
func TestProjectV2PriceConditionRejectsUnknownParts(t *testing.T) {
	for _, source := range []string{
		`{}`,
		`{"region":{"equals":"us"}}`,
		`{"not":{"region":{"equals":"global"}}}`,
		`{"utc_hours":{"gte":"01:00"},"region":{"equals":"us"}}`,
		`{"any":[{"utc_hours":{"gte":"01:00"}},{"batch":{"equals":true}}]}`,
		`{"any":[]}`,
		`{"utc_days":{"in":[]}}`,
		`{"utc_days":{"in":["someday"]}}`,
		`{"utc_hours":{"gt":"01:00"}}`,
		`{"utc_hours":{"gte":"1:00"}}`,
		`{"holiday":{"equals":"US"}}`,
	} {
		var when map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(source), &when))
		_, supported := projectV2PriceCondition(when, "deepseek")
		require.False(t, supported, source)
	}
}

// A service tier and hours can restrict the same rule, and both are retained.
func TestProjectV2PriceConditionCombinesTierAndHours(t *testing.T) {
	var when map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(`{"service_tier":{"equals":"priority"},"utc_hours":{"gte":"13:00"}}`), &when))
	row, supported := projectV2PriceCondition(when, "openai")
	require.True(t, supported)
	require.Equal(t, "priority", row.Tier)
	require.Equal(t, &TimeCondition{From: "13:00"}, row.Recurring)
}
