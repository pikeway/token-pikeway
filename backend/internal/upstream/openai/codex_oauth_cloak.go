package openai

import (
	"net/http"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// codex_oauth_cloak.go resolves and applies the User-Agent used while Codex
// OAuth cloaking is active.
// A nonblank configured User-Agent overrides the built-in cloaking User-Agent
// after outer whitespace trimming, mirroring header-defaults.user-agent
// precedence over the compiled cloaking identity. Control characters and CR/LF
// are rejected so an invalid configured value falls back to the built-in UA
// instead of reaching the wire. The pure cloaking helpers leave Originator and
// every other header unchanged and do nothing when the resolved value is empty.
// ApplyCodexOAuthCloakIdentity adds the final OAuth-only originator alignment
// used after provider header overrides on HTTP, SSE, and WebSocket requests.

// ResolveCodexOAuthCloakUserAgent returns trimmed configuredUA when it is
// nonblank and free of disallowed control bytes, and otherwise returns
// builtinUA unchanged.
func ResolveCodexOAuthCloakUserAgent(builtinUA string, configuredUA string) string {
	if value := cleanCodexOAuthCloakUserAgent(configuredUA); value != "" {
		return value
	}
	return builtinUA
}

// ApplyCodexOAuthCloakHeaders writes the resolved cloaking User-Agent into a
// header map, removing noncanonical case spellings of User-Agent so a stale
// lowercase key cannot also reach the upstream request. Originator and other
// headers are preserved; nil maps and empty resolved values are no-ops. An
// http.Header value can be passed directly.
func ApplyCodexOAuthCloakHeaders(headers map[string][]string, builtinUA string, configuredUA string) {
	if headers == nil {
		return
	}
	userAgent := ResolveCodexOAuthCloakUserAgent(builtinUA, configuredUA)
	if userAgent == "" {
		return
	}
	const canonicalKey = "User-Agent"
	for key := range headers {
		if key != canonicalKey && strings.EqualFold(key, canonicalKey) {
			delete(headers, key)
		}
	}
	headers[canonicalKey] = []string{userAgent}
}

// ApplyCodexOAuthCloakRequestUserAgent applies the cloaking User-Agent override
// to an HTTP or SSE request. Nil requests are ignored, and Originator or other
// headers on the request remain unchanged.
func ApplyCodexOAuthCloakRequestUserAgent(req *http.Request, builtinUA string, configuredUA string) {
	if req == nil {
		return
	}
	ApplyCodexOAuthCloakHeaders(req.Header, builtinUA, configuredUA)
}

// ConfiguredOAuthCloakUserAgent returns the explicit OAuth cloaking User-Agent
// override. A nonblank explicit callback value wins; otherwise the persisted
// global Codex User-Agent override is used. The fallback identities returned by
// ConfiguredCodexUserAgent when no admin override is stored (or when the settings
// resolver is absent) are treated as unset so recognizable official client
// identities are not masked by a fallback default.
func ConfiguredOAuthCloakUserAgent(explicit func() string) string {
	if explicit != nil {
		if value := cleanCodexOAuthCloakUserAgent(explicit()); value != "" {
			return value
		}
	}
	value := cleanCodexOAuthCloakUserAgent(ConfiguredCodexUserAgent())
	if value == "" || value == clientmeta.CodexBrowserUserAgent || value == clientmeta.CodexCLIUserAgent {
		return ""
	}
	return value
}

// ApplyCodexOAuthCloakIdentity aligns the final User-Agent and originator of an
// OAuth Codex request after header overrides and final provider header steps.
// API-key requests (isOAuth false) and nil headers are left untouched. A clean
// nonblank configuredUA forces User-Agent: when originator is present, official
// Codex values receive their paired originator while nonofficial configured
// values receive the built-in official originator. An intentionally absent
// originator is never synthesized (preserving the Messages bridge contract and
// matching EnforceCodexIdentityHeadersWithUA); without configuredUA it skips
// pairing, and with configuredUA it still receives the configured User-Agent.
// When originator is present and configuredUA is blank, a recognizable official
// User-Agent is kept with its paired originator and any other value receives the
// built-in official Codex pair.
func ApplyCodexOAuthCloakIdentity(headers http.Header, isOAuth bool, configuredUA string) {
	if !isOAuth || headers == nil {
		return
	}
	builtinOriginator, builtinUA := codexBuiltinCloakIdentity()
	if configured := cleanCodexOAuthCloakUserAgent(configuredUA); configured != "" {
		ApplyCodexOAuthCloakHeaders(headers, builtinUA, configured)
		if headers.Get("originator") == "" {
			return
		}
		if originator, _, ok := clientmeta.PairCodexClientIdentity(configured); ok {
			headers.Set("originator", originator)
		} else {
			headers.Set("originator", builtinOriginator)
		}
		return
	}
	if headers.Get("originator") == "" {
		return
	}
	if originator, pairedUA, ok := clientmeta.PairCodexClientIdentity(headers.Get("User-Agent")); ok {
		headers.Set("User-Agent", pairedUA)
		headers.Set("originator", originator)
		return
	}
	ApplyCodexOAuthCloakHeaders(headers, builtinUA, "")
	headers.Set("originator", builtinOriginator)
}

func codexBuiltinCloakIdentity() (originator, userAgent string) {
	if originator, userAgent, ok := clientmeta.PairCodexClientIdentity(CodexCanonicalUserAgent()); ok {
		return originator, userAgent
	}
	return clientmeta.CodexDefaultOriginator, clientmeta.CodexCLIUserAgent
}

func cleanCodexOAuthCloakUserAgent(raw string) string {
	for i := range len(raw) {
		if (raw[i] < 0x20 && raw[i] != '\t') || raw[i] == 0x7f {
			return ""
		}
	}
	return strings.TrimSpace(raw)
}
