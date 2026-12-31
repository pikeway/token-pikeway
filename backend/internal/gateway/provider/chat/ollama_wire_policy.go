package chat

import (
	"github.com/TokenFlux/TokenRouter/internal/egress"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/ollama"
)

// OpenAIChatReasoningContentExtraKey is the provider extra switch that mirrors
// reasoning and reasoning_content on native Chat. Servers such as vLLM and
// SGLang return reasoning, while many clients read only reasoning_content.
const OpenAIChatReasoningContentExtraKey = "openai_chat_reasoning_content"

// ollama_wire_policy.go selects Ollama Cloud Chat compatibility and applies
// request and response normalization.
// Ollama Cloud compatibility applies to OpenAI API Key targets whose resolved
// upstream text protocol is Chat. Saved usage metadata or a recognized cloud
// base URL identifies those targets, and the same gate controls request,
// JSON-response, and SSE-line normalization.

// IsOllamaCloudRawChatCompletionsProvider recognizes every target of the Ollama
// Cloud platform, whose callers are already on the Chat path, and OpenAI API Key
// targets using resolved Chat routing. Any known Ollama usage key is sufficient
// evidence; otherwise a string base_url credential must identify an Ollama
// Cloud host.
func IsOllamaCloudRawChatCompletionsProvider(provider *gatewayprovider.ExecutionProvider) bool {
	if provider != nil && provider.Record.Platform == capability.PlatformOllamaCloud {
		return true
	}
	if provider == nil || provider.Record.Platform != capability.PlatformOpenAI || provider.Record.Type != capability.ProviderTypeAPIKey {
		return false
	}
	// Manual routing and probe results are stored separately; enable the bridge when their resolved protocol is Chat.
	if providercore.ResolveUpstreamTextProtocol(
		provider.Record.Extra,
		openai.TextProtocolResponses,
	) != openai.TextProtocolChatCompletions {
		return false
	}
	if ProviderHasOllamaCloudUsageExtra(provider) {
		return true
	}
	if provider.Record.Credentials == nil {
		return false
	}
	baseURL, _ := provider.Record.Credentials["base_url"].(string)
	return egress.IsOllamaCloudUpstream(baseURL)
}

// ProviderHasOllamaCloudUsageExtra reports whether any session, auto-refresh,
// or snapshot key is present in Extra. Presence is sufficient regardless of
// its value, and nil targets or extras return false.
func ProviderHasOllamaCloudUsageExtra(provider *gatewayprovider.ExecutionProvider) bool {
	if provider == nil || provider.Record.Extra == nil {
		return false
	}
	for _, key := range []string{
		providercore.OllamaCloudUsageSessionExtraKey,
		providercore.OllamaCloudUsageAutoRefreshExtraKey,
		providercore.OllamaCloudUsageSnapshotExtraKey,
	} {
		if _, ok := provider.Record.Extra[key]; ok {
			return true
		}
	}
	return false
}

// mirrorsReasoningContent selects Ollama Cloud Chat targets and the OpenAI API
// key providers that turned the mirroring on. Callers are on the Chat path, so
// an API key provider of any platform whose Chat address is Ollama Cloud counts.
func mirrorsReasoningContent(provider *gatewayprovider.ExecutionProvider) bool {
	if IsOllamaCloudRawChatCompletionsProvider(provider) {
		return true
	}
	if provider == nil || provider.Record.Type != capability.ProviderTypeAPIKey {
		return false
	}
	target := providercore.ProtocolTarget{Record: gatewayprovider.ExecutionRecord(provider), Protocol: protocol.ProtocolOpenAIChatCompletions}
	if egress.IsOllamaCloudUpstream(target.BaseURL()) {
		return true
	}
	return provider.Record.Platform == capability.PlatformOpenAI &&
		provider.Record.GetExtraBool(OpenAIChatReasoningContentExtraKey)
}

// ApplyOllamaCloudRawChatCompletionsRequest delegates request normalization
// for targets that mirror reasoning fields. Other targets and empty bodies
// pass through unchanged; the upstream normalizer controls malformed-body and
// update-error handling.
func ApplyOllamaCloudRawChatCompletionsRequest(provider *gatewayprovider.ExecutionProvider, body []byte) []byte {
	if !mirrorsReasoningContent(provider) || len(body) == 0 {
		return body
	}
	return ollama.NormalizeOllamaCloudChatCompletionsRequest(body)
}

// ApplyOllamaCloudRawChatCompletionsResponse delegates JSON-response
// normalization for targets that mirror reasoning fields. Other targets and
// empty bodies pass through unchanged, retaining their existing response
// representation.
func ApplyOllamaCloudRawChatCompletionsResponse(provider *gatewayprovider.ExecutionProvider, body []byte) []byte {
	if !mirrorsReasoningContent(provider) || len(body) == 0 {
		return body
	}
	return ollama.NormalizeOllamaCloudChatCompletionsResponseJSON(body)
}

// ApplyOllamaCloudRawChatCompletionsSSELine delegates stream-line
// normalization for targets that mirror reasoning fields. Other targets and
// empty lines pass through unchanged, allowing the output reader to retain
// non-Ollama framing.
func ApplyOllamaCloudRawChatCompletionsSSELine(provider *gatewayprovider.ExecutionProvider, line string) string {
	if !mirrorsReasoningContent(provider) || line == "" {
		return line
	}
	return ollama.NormalizeOllamaCloudChatCompletionsSSELine(line)
}
