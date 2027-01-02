package capture

import (
	"testing"

	"github.com/stretchr/testify/require"

	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

func TestProjectOpenAICompletionResult_ServedModelHeader(t *testing.T) {
	chatGPT := &provider.Record{Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}
	apiKey := &provider.Record{Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey}
	for _, tc := range []struct {
		name     string
		provider *provider.Record
		declared string
		served   string
		ws       bool
		want     string
	}{
		{"moved to another model", chatGPT, "gpt-5.5", "gpt-5.2", false, "gpt-5.2"},
		{"no model in the reply", chatGPT, "", "gpt-5.2", false, "gpt-5.2"},
		{"served as requested", chatGPT, "gpt-5.5", "gpt-5.5", false, "gpt-5.5"},
		{"no header", chatGPT, "gpt-5.5", "", false, "gpt-5.5"},
		{"handshake of an earlier turn", chatGPT, "gpt-5.5", "gpt-5.2", true, "gpt-5.5"},
		{"API key header", apiKey, "gpt-5.5", "gpt-5.2", false, "gpt-5.5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := ProjectOpenAICompletionResult(&gatewayexecution.Observation{
				ModelIdentity:   gatewayexecution.ModelIdentity{Model: "gpt-5.5", UpstreamModel: "gpt-5.5", UpstreamResponseModel: tc.declared},
				UpstreamHeaders: map[string][]string{"Openai-Model": {tc.served}},
				OpenAIWSMode:    tc.ws,
			}, tc.provider)
			require.Equal(t, tc.want, out.UpstreamResponseModel)
		})
	}
}
