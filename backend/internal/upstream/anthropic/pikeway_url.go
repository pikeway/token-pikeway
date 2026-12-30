package anthropic

import (
	"net/url"
	"strings"
)

// pikeway_url.go builds Anthropic endpoints for validated provider bases. The
// Cloudflare account REST Messages endpoint rejects the beta query; other
// destinations and token-counting endpoints retain their existing query behavior.

// PikewayMessagesEndpoint adds the Messages path and supported beta query to an
// already validated base. It does not replace URL allowlist or redirect checks.
func PikewayMessagesEndpoint(base, path string) string {
	target := strings.TrimRight(base, "/") + path
	parsed, err := url.Parse(target)
	if err == nil && path == "/v1/messages" && strings.EqualFold(parsed.Scheme, "https") && parsed.User == nil &&
		parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == "" && parsed.RawPath == "" {
		host := strings.ToLower(parsed.Host)
		parts := strings.Split(parsed.Path, "/")
		if (host == "api.cloudflare.com" || host == "api.cloudflare.com:443") && len(parts) == 8 &&
			parts[0] == "" && parts[1] == "client" && parts[2] == "v4" && parts[3] == "accounts" &&
			parts[4] != "" && parts[4] != "." && parts[4] != ".." && parts[5] == "ai" && parts[6] == "v1" && parts[7] == "messages" {
			return target
		}
	}
	return target + "?beta=true"
}
