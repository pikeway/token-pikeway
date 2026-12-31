package provider

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// TestUsageMonitorPlatformsReturnsIndependentSelection mutates one returned
// candidate list before asking for another. It checks declaration order remains
// stable and callers cannot change later monitoring rounds through the slice.
func TestUsageMonitorPlatformsReturnsIndependentSelection(t *testing.T) {
	t.Parallel()
	platforms := UsageMonitorPlatforms()
	require.Equal(t, []string{capability.PlatformKimi, capability.PlatformZhipu, capability.PlatformDeepseek, capability.PlatformMinimax, capability.PlatformCommandCode, capability.PlatformCline}, platforms)
	platforms[0] = capability.PlatformOpenAI
	require.Equal(t, []string{capability.PlatformKimi, capability.PlatformZhipu, capability.PlatformDeepseek, capability.PlatformMinimax, capability.PlatformCommandCode, capability.PlatformCline}, UsageMonitorPlatforms())
}

// TestResponsesOperationPathRetainsPlatformSuffixes compares the unversioned
// DeepSeek operation with versioned endpoints and an unknown platform. It checks
// the shared URL builder receives the existing suffix for every declaration.
func TestResponsesOperationPathRetainsPlatformSuffixes(t *testing.T) {
	t.Parallel()
	require.Equal(t, "/responses", ResponsesOperationPath(capability.PlatformDeepseek))
	for _, platform := range []string{capability.PlatformKimi, capability.PlatformZhipu, capability.PlatformMinimax, capability.PlatformOpenAI, capability.PlatformOpenCode, "unknown"} {
		require.Equal(t, "/v1/responses", ResponsesOperationPath(platform))
	}
}

// TestRequiresStatelessResponses compares DeepSeek, Kimi, MiniMax, Zhipu, and
// OpenAI platform records, including Kimi and MiniMax coding modes. It checks
// that native Responses support follows platform identity for those supplied
// configurations.
func TestRequiresStatelessResponses(t *testing.T) {
	t.Parallel()
	require.True(t, (ProtocolTarget{Record: &Record{Platform: capability.PlatformDeepseek}}).RequiresStatelessResponses())
	require.True(t, (ProtocolTarget{Record: &Record{Platform: capability.PlatformKimi}}).RequiresStatelessResponses())
	require.True(t, (ProtocolTarget{Record: &Record{Platform: capability.PlatformKimi, Credentials: map[string]any{"provider_mode": ProviderModeCoding}}}).RequiresStatelessResponses())
	require.True(t, (ProtocolTarget{Record: &Record{Platform: capability.PlatformMinimax}}).RequiresStatelessResponses())
	require.True(t, (ProtocolTarget{Record: &Record{Platform: capability.PlatformMinimax, Credentials: map[string]any{"provider_mode": ProviderModeCoding}}}).RequiresStatelessResponses())
	require.False(t, (ProtocolTarget{Record: &Record{Platform: capability.PlatformZhipu}}).RequiresStatelessResponses())
	require.False(t, (ProtocolTarget{Record: &Record{Platform: capability.PlatformOpenAI}}).RequiresStatelessResponses())
}

// TestPrepareChatRequestBodyConvertsDeveloperRole selects strict upstreams by
// platform, destination host, and OpenCode model. Other destinations keep the
// supplied bytes.
func TestPrepareChatRequestBodyConvertsDeveloperRole(t *testing.T) {
	const relay = "https://relay.example/v1/chat/completions"
	for _, tc := range []struct {
		platform, target, model string
		converted               bool // developer becomes system
	}{
		{capability.PlatformDeepseek, relay, "deepseek-v4-pro", true},
		{capability.PlatformKimi, relay, "kimi-k3", true},
		{capability.PlatformZhipu, relay, "glm-5", true},
		{capability.PlatformMinimax, relay, "MiniMax-M3", false},
		{capability.PlatformOpenAI, relay, "deepseek-v4-pro", false},
		{capability.PlatformOpenAI, "https://api.moonshot.ai/v1/chat/completions", "kimi-k3", true},
		{capability.PlatformOpenAI, "https://opencode.ai/inference/v1/chat/completions", "deepseek-v4-pro", true},
		{capability.PlatformOpenCode, relay, "deepseek-v4-pro", true},
		{capability.PlatformOpenCode, relay, "gpt-5.6", false},
	} {
		body := `{"model":"` + tc.model + `","messages":[{"role":"developer","content":"rules"}]}`
		want := body
		if tc.converted {
			want = `{"model":"` + tc.model + `","messages":[{"role":"system","content":"rules"}]}`
		}
		got, err := (&Record{Platform: tc.platform, Type: capability.ProviderTypeAPIKey}).PrepareChatRequestBody(tc.target, []byte(body))
		require.NoError(t, err)
		require.Equal(t, want, string(got), "%s %s %s", tc.platform, tc.target, tc.model)
	}
}
