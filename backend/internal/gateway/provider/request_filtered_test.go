package provider

import (
	"testing"

	"github.com/stretchr/testify/require"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// request_filtered_test.go verifies trusted pool-mode candidate host eligibility.

func TestOpenAIRequestFilteredHost(t *testing.T) {
	trusted := []string{"a.example", "b.example"}
	base := func() *ExecutionProvider {
		return &ExecutionProvider{Record: providercore.Record{
			ID: 1, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey, Status: providercore.StatusActive, Schedulable: true,
			Credentials: map[string]any{"base_url": "https://B.Example:8443/v1", "pool_mode": true},
		}}
	}
	require.Equal(t, "b.example", OpenAIRequestFilteredHost(base(), trusted))

	cases := map[string]func(*ExecutionProvider){
		"empty trusted": func(*ExecutionProvider) {},
		"not pool":      func(p *ExecutionProvider) { delete(p.Record.Credentials, "pool_mode") },
		"passthrough":   func(p *ExecutionProvider) { p.Record.Extra = map[string]any{"openai_passthrough": true} },
		"custom code skip": func(p *ExecutionProvider) {
			p.Record.Credentials["custom_error_codes_enabled"] = true
			p.Record.Credentials["custom_error_codes"] = []any{float64(429)}
		},
		"force chat route": func(p *ExecutionProvider) {
			p.Record.Extra = map[string]any{"openai_text_route_mode": "force_chat_completions"}
		},
		"http scheme":    func(p *ExecutionProvider) { p.Record.Credentials["base_url"] = "http://b.example" },
		"userinfo":       func(p *ExecutionProvider) { p.Record.Credentials["base_url"] = "https://u:p@b.example" },
		"query":          func(p *ExecutionProvider) { p.Record.Credentials["base_url"] = "https://b.example?x=1" },
		"fragment":       func(p *ExecutionProvider) { p.Record.Credentials["base_url"] = "https://b.example#frag" },
		"untrusted host": func(p *ExecutionProvider) { p.Record.Credentials["base_url"] = "https://untrusted.example" },
		"oauth type":     func(p *ExecutionProvider) { p.Record.Type = capability.ProviderTypeOAuth },
		"non-openai":     func(p *ExecutionProvider) { p.Record.Platform = capability.PlatformAnthropic },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := base()
			if name == "empty trusted" {
				require.Empty(t, OpenAIRequestFilteredHost(p, nil))
				return
			}
			mutate(p)
			require.Empty(t, OpenAIRequestFilteredHost(p, trusted))
		})
	}
	require.Empty(t, OpenAIRequestFilteredHost(nil, trusted))
}
