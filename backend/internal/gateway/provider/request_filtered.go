package provider

import (
	"net/url"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
)

// request_filtered.go resolves trusted HTTPS gateway hostnames for pool-mode OpenAI
// API-key providers that serve native Responses directly.

// OpenAIRequestFilteredHost returns the normalized hostname when target is an
// OpenAI API-key pool provider with error-code 400 handling enabled, native
// Responses routing, no passthrough, and an HTTPS base URL without credentials,
// query, or fragment whose hostname appears in trustedHosts. Otherwise it returns "".
// Port, userinfo, and path differences never make a distinct host identity.
func OpenAIRequestFilteredHost(target *ExecutionProvider, trustedHosts []string) string {
	if target == nil || len(trustedHosts) == 0 {
		return ""
	}
	if routeProtocol := target.Route.Protocol(); routeProtocol != "" && routeProtocol != protocol.ProtocolOpenAIResponses {
		return ""
	}
	if ExecutionModelPolicy(target).RawChat() {
		return ""
	}
	view := target.View()
	if !view.IsPoolMode() || !view.IsOpenAIApiKey() || view.IsOpenAIPassthroughEnabled() ||
		!view.ShouldHandleErrorCode(400) || !view.SupportsOpenAIEndpointCapability(providercore.OpenAIEndpointCapabilityResponses, nil) {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(ExecutionProtocolTarget(target).BaseURL()))
	if err != nil || u == nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return ""
	}
	for _, trusted := range trustedHosts {
		if strings.EqualFold(host, strings.TrimSpace(trusted)) {
			return host
		}
	}
	return ""
}
