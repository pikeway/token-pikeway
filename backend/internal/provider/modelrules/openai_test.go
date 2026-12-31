package modelrules

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
)

// openai_test.go tests GPT-6.2 subscription tier entitlements and base model resolution.

func TestGPT62ModelID(t *testing.T) {
	for input, want := range map[string]string{
		"gpt-6.2-sol":                "gpt-6.2-sol",
		"openai/gpt-6.2-sol-max":     "gpt-6.2-sol",
		" GPT_6.2_Astra_high ":       "gpt-6.2-astra",
		"gpt-6.2-sol-openai-compact": "gpt-6.2-sol",
		"gpt-6.2-astra-2026-11-18":   "",
		"gpt-6.2":                    "",
		"claude-sonnet-4-5":          "",
	} {
		require.Equal(t, want, GPT62ModelID(input), input)
	}
}

func TestGPT62PlanServiceTiersPicker(t *testing.T) {
	fastOnly := []string{"priority"}
	both := []string{"priority", "ultrafast"}
	for _, tc := range []struct {
		name     string
		plan     string
		typeName string
		model    string
		declared *[]string
		want     []string
	}{
		{name: "pro sol from fast catalog", plan: "pro", typeName: "oauth", model: "gpt-6.2-sol", declared: &fastOnly, want: []string{"priority", "ultrafast"}},
		{name: "pro astra excluded", plan: "pro", typeName: "oauth", model: "gpt-6.2-astra", declared: &fastOnly, want: []string{"priority"}},
		{name: "chatgpt pro alias unknown catalog", plan: "chatgpt_pro", typeName: "oauth", model: "gpt-6.2-sol-max", declared: nil, want: []string{"priority", "ultrafast"}},
		{name: "pro max astra", plan: "pro_max", typeName: "oauth", model: "gpt-6.2-astra", declared: &fastOnly, want: []string{"priority", "ultrafast"}},
		{name: "pro max hyphenated sol", plan: "Pro-Max", typeName: "setup-token", model: "gpt-6.2-sol", declared: nil, want: []string{"priority", "ultrafast"}},
		{name: "pro lite excluded", plan: "prolite", typeName: "oauth", model: "gpt-6.2-sol", declared: &fastOnly, want: []string{"priority"}},
		{name: "plus cannot inherit catalog ultrafast", plan: "plus", typeName: "oauth", model: "gpt-6.2-sol", declared: &both, want: []string{"priority"}},
		{name: "unknown plan cannot inherit catalog ultrafast", plan: "enterprise", typeName: "oauth", model: "gpt-6.2-astra", declared: &both, want: []string{"priority"}},
		{name: "api key unaffected", plan: "pro", typeName: "apikey", model: "gpt-6.2-sol", declared: &both, want: []string{"priority", "ultrafast"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := ViewFromLookup(func(string) modelcatalog.Attributes {
				return modelcatalog.Attributes{ServiceTiers: tc.declared}
			})
			target := Target{
				Model: tc.model, Platform: "openai", ProviderType: tc.typeName, PlanType: tc.plan,
				UpstreamProtocol: "openai_responses", ClientProtocol: "openai_responses",
			}
			resolved := view.Resolve(target, modelcatalog.Attributes{})
			require.NotNil(t, resolved.Attributes.ServiceTiers)
			require.Equal(t, tc.want, *resolved.Attributes.ServiceTiers)
			if tc.typeName != "apikey" {
				require.Equal(t, "plan", resolved.Sources["service_tier"])
			}
		})
	}
}

// TestGPT62ExplicitServiceTiersOverridePlan checks that an administrator grant
// or restriction wins over the subscription default.
func TestGPT62ExplicitServiceTiersOverridePlan(t *testing.T) {
	fast := []string{"priority"}
	view := ViewFromLookup(func(string) modelcatalog.Attributes {
		return modelcatalog.Attributes{ServiceTiers: &fast}
	})
	for plan, want := range map[string][]string{
		"enterprise": {"priority", "ultrafast"},
		"promax":     {"priority"},
	} {
		target := Target{
			Model: "gpt-6.2-astra", Platform: "openai", ProviderType: "oauth", PlanType: plan,
			UpstreamProtocol: "openai_responses", ClientProtocol: "openai_responses",
		}
		resolved := view.Resolve(target, modelcatalog.Attributes{ServiceTiers: &want})
		require.Equal(t, want, *resolved.Attributes.ServiceTiers, plan)
		require.Equal(t, "config", resolved.Sources["service_tier"], plan)
	}
}
