package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
	"github.com/TokenFlux/TokenRouter/internal/usage"
)

// pikeway_response_model_test.go checks opt-in disclosure and private fields.

// TestFromUsage_ResponseModelDisclosure checks opt-in boundaries, historical
// fallback order and omission against the client-facing requested model.
func TestFromUsage_ResponseModelDisclosure(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		response, upstream       *string
		model, requested         string
		enabled                  bool
		flag                     any
		missingGroup, wrongGroup bool
		want                     *string
	}{
		{name: "default off", response: new("response"), model: "internal", enabled: true},
		{name: "explicit off", response: new("response"), model: "internal", enabled: true, flag: false},
		{name: "malformed flag", response: new("response"), model: "internal", enabled: true, flag: "true"},
		{name: "inactive draft", response: new("response"), model: "internal", flag: true},
		{name: "missing group", response: new("response"), model: "internal", enabled: true, flag: true, missingGroup: true},
		{name: "wrong group", response: new("response"), model: "internal", enabled: true, flag: true, wrongGroup: true},
		{name: "response wins", response: new(" response "), upstream: new("outbound"), model: "internal", requested: "alias", enabled: true, flag: true, want: new("response")},
		{name: "blank response uses upstream", response: new(" "), upstream: new(" outbound "), model: "internal", requested: "alias", enabled: true, flag: true, want: new("outbound")},
		{name: "history uses model", model: "internal", requested: "prefix/alias", enabled: true, flag: true, want: new("internal")},
		{name: "same requested omits", response: new("alias"), upstream: new("outbound"), model: "internal", requested: "alias", enabled: true, flag: true},
		{name: "missing requested uses model", response: new("internal"), model: "internal", enabled: true, flag: true},
		{name: "all blank", response: new(" "), upstream: new(" "), model: " ", requested: "alias", enabled: true, flag: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := &accessview.GroupConfig{ID: 7, RoutingPolicy: accessview.GroupRoutingPolicy{Enabled: tc.enabled, FeaturesConfig: accessview.GroupFeaturesConfig{"expose_response_model": tc.flag}}}
			if tc.missingGroup {
				group = nil
			} else if tc.wrongGroup {
				group.ID = 8
			}
			row := &usage.UsageLog{GroupID: new(int64(7)), Group: group, Model: tc.model, RequestedModel: tc.requested, UpstreamResponseModel: tc.response, UpstreamModel: tc.upstream, ModelMappingChain: new("private-chain"), ProviderStatsCost: new(1.23)}
			got := FromUsage(row)
			require.Equal(t, tc.want, got.ResponseModel)
			body, err := json.Marshal(got)
			require.NoError(t, err)
			var fields map[string]any
			require.NoError(t, json.Unmarshal(body, &fields))
			for _, key := range []string{"upstream_model", "upstream_response_model", "upstream_model_mismatch", "model_mapping_chain", "provider_stats_cost", "provider_rate_multiplier"} {
				require.NotContains(t, fields, key)
			}
			if tc.want == nil {
				require.NotContains(t, fields, "response_model")
			}
			require.Nil(t, FromUsageAdmin(row).ResponseModel)
		})
	}
	require.Nil(t, FromUsage(nil))
}
