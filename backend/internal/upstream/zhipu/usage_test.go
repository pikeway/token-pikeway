package zhipu

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream/usagecontract"
)

// A weekly reset can appear before a five-hour reset in the same quota
// response. The fixtures check that explicit units retain window identity,
// while missing-unit observations use the vacant-slot heuristic and unrelated
// allowance types produce no token window.

// TestParseZhipuTokenTiers_UnitClassification places the weekly reset before
// the five-hour reset. It checks that explicit units still select the correct
// window order and percentage values.
func TestParseZhipuTokenTiers_UnitClassification(t *testing.T) {
	t.Parallel()
	// Reverse chronological order in the fixture so reset sorting would
	// assign the wrong windows if it overrode the explicit unit
	// identifiers.
	data := gjson.Parse(`{
		"limits": [
			{"type":"TOKENS_LIMIT","unit":6,"percentage":70,"nextResetTime":1700000000000},
			{"type":"TOKENS_LIMIT","unit":3,"percentage":20,"nextResetTime":1700000099999}
		]
	}`)
	tiers := ParseZhipuTokenTiers(data)
	require.Len(t, tiers, 2)
	require.Equal(t, "5h", tiers[0].Window)
	// Use an absolute tolerance for the decoded percentage comparison.
	require.InDelta(t, 20.0, tiers[0].UsedPercent, 1e-9)
	require.Equal(t, "7d", tiers[1].Window)
	// Compare the weekly percentage with the same absolute tolerance.
	require.InDelta(t, 70.0, tiers[1].UsedPercent, 1e-9)
}

// TestParseZhipuTokenTiers_SingleTierOldPlan supplies one explicitly identified
// five-hour token entry. It checks that the parser returns exactly one
// observation in that slot, so a weekly entry is optional.
func TestParseZhipuTokenTiers_SingleTierOldPlan(t *testing.T) {
	t.Parallel()
	data := gjson.Parse(`{"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":15,"nextResetTime":1700000000000}]}`)
	tiers := ParseZhipuTokenTiers(data)
	require.Len(t, tiers, 1)
	require.Equal(t, "5h", tiers[0].Window)
}

// TestParseZhipuTokenTiers_FallbackHeuristic omits both units and supplies a
// reset for just one entry. It checks that the missing-reset entry fills the
// five-hour slot and the remaining entry fills weekly.
func TestParseZhipuTokenTiers_FallbackHeuristic(t *testing.T) {
	t.Parallel()
	// Omit both unit identities and one reset so classification has to
	// exercise missing-reset precedence while filling the two initially
	// vacant slots.
	data := gjson.Parse(`{
		"limits": [
			{"type":"TOKENS_LIMIT","percentage":50,"nextResetTime":1700000000000},
			{"type":"TOKENS_LIMIT","percentage":10}
		]
	}`)
	tiers := ParseZhipuTokenTiers(data)
	require.Len(t, tiers, 2)
	require.Equal(t, "5h", tiers[0].Window)
	// Check the short-window percentage with the fixture's floating-point
	// tolerance.
	require.InDelta(t, 10.0, tiers[0].UsedPercent, 1e-9)
	require.Equal(t, "7d", tiers[1].Window)
	// Apply the same absolute tolerance to the weekly observation.
	require.InDelta(t, 50.0, tiers[1].UsedPercent, 1e-9)
}

// TestParseZhipuTokenTiers_IgnoresNonTokenEntries supplies an OTHER_LIMIT entry
// with a recognized unit. It checks that an unrelated allowance type cannot
// create a percentage observation despite that unit value.
func TestParseZhipuTokenTiers_IgnoresNonTokenEntries(t *testing.T) {
	t.Parallel()
	data := gjson.Parse(`{"limits":[{"type":"OTHER_LIMIT","unit":3,"percentage":99}]}`)
	require.Empty(t, ParseZhipuTokenTiers(data))
}

// TestParseZhipuTokenTiers_CreditUnits keeps credit windows apart by unit when
// the week resets first, and skips entries without a readable percentage.
func TestParseZhipuTokenTiers_CreditUnits(t *testing.T) {
	t.Parallel()
	tiers := ParseZhipuTokenTiers(gjson.Parse(`{"limits":[
		{"type":"CREDIT_LIMIT","unit":3,"nextResetTime":1700000000000},
		{"type":"CREDIT_LIMIT","unit":6,"percentage":90,"nextResetTime":1700000000000},
		{"type":"CREDIT_LIMIT","unit":3,"percentage":14,"nextResetTime":1700000099999}]}`))
	require.Len(t, tiers, 2)
	require.InDelta(t, 14, tiers[0].UsedPercent, 0)
	require.InDelta(t, 90, tiers[1].UsedPercent, 0)
}

// TestTeamHeadersCarryPrefixes accepts team identifiers with or without their
// prefix, since bare ones make the endpoint return empty data.
func TestTeamHeadersCarryPrefixes(t *testing.T) {
	for _, ids := range [][2]string{{"abc", "xyz"}, {" ORG-abc ", "proj_xyz"}} {
		var got http.Header
		_, err := (&ZhipuCodingUsageAdapter{}).Query(t.Context(), &usagecontract.Request{
			BaseURL: "https://open.bigmodel.cn", APIKey: "k", ZhipuOrganization: ids[0], ZhipuProject: ids[1],
			Context:      func(ctx context.Context) context.Context { return ctx },
			ApplyHeaders: func(http.Header) {},
			Do: func(r *http.Request) (*http.Response, error) {
				got = r.Header
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":5}]}}`))}, nil
			},
		})
		require.NoError(t, err)
		require.Equal(t, "org-abc", got.Get("bigmodel-organization"))
		require.Equal(t, "proj_xyz", got.Get("bigmodel-project"))
	}
	require.Empty(t, prefixedTeamID("org-", "org-"))
}
