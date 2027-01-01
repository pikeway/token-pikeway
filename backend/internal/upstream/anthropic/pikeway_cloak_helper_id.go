package anthropic

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// pikeway_cloak_helper_id.go decides whether Claude helper requests carry x-client-request-id and applies that rule to requests.
// Claude Code 2.1.258 synthesizes x-client-request-id only for direct api.anthropic.com targets. Custom base URLs
// receive a request ID on a helper only when the caller already supplied one; otherwise the header stays absent.

const (
	claudeCloakFirstPartyHostname  = "api.anthropic.com"
	claudeCloakFirstPartyHTTPSPort = "443"
	claudeCloakRequestIDHeader     = "x-client-request-id"
)

// ShouldAttachClaudeHelperRequestID reports whether a target URL is Anthropic's first-party HTTPS API origin.
// Matching uses exact hostname api.anthropic.com case-insensitively (no subdomains, no trailing dot), https scheme,
// no URL userinfo, and an empty or 443 port. Malformed URLs and bare hosts without a scheme return false.
func ShouldAttachClaudeHelperRequestID(targetURL string) bool {
	return claudeCloakIsFirstPartyURL(targetURL)
}

// ApplyClaudeHelperRequestID applies Claude Code's x-client-request-id policy to req in place.
// First-party targets always carry a request ID: a caller-supplied value is kept under the wire casing, otherwise a
// fresh UUIDv4 is written. Non-first-party helper requests keep a caller-supplied ID and otherwise have all spellings
// of the header removed so no synthesized UUID reaches a custom upstream. Non-helper requests on custom upstreams
// are left untouched. By default caller presence is read from req.Header; pass incomingHeaders when req.Header may
// already hold a header synthesized by an earlier pipeline stage. Nil requests are ignored.
func ApplyClaudeHelperRequestID(req *http.Request, isHelper bool, incomingHeaders ...http.Header) {
	if req == nil {
		return
	}
	targetURL := ""
	if req.URL != nil {
		targetURL = req.URL.String()
	}
	firstParty := claudeCloakIsFirstPartyURL(targetURL)
	if !firstParty && !isHelper {
		return
	}
	existing := claudeCloakExistingHeaderValue(req.Header, claudeCloakRequestIDHeader)
	if len(incomingHeaders) > 0 {
		existing = claudeCloakExistingHeaderValue(incomingHeaders[0], claudeCloakRequestIDHeader)
	}
	switch {
	case firstParty && existing != "":
		claudeCloakWriteSingleHeaderValue(req.Header, claudeCloakRequestIDHeader, existing)
	case firstParty:
		if req.Header == nil {
			req.Header = make(http.Header)
		}
		claudeCloakWriteSingleHeaderValue(req.Header, claudeCloakRequestIDHeader, GenerateRandomUUID())
	case existing != "":
		claudeCloakWriteSingleHeaderValue(req.Header, claudeCloakRequestIDHeader, existing)
	default:
		claudeCloakDeleteAllHeaderForms(req.Header, claudeCloakRequestIDHeader)
	}
}

func claudeCloakIsFirstPartyURL(targetURL string) bool {
	trimmed := strings.TrimSpace(targetURL)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil || u.User != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	if !strings.EqualFold(u.Hostname(), claudeCloakFirstPartyHostname) {
		return false
	}
	port := u.Port()
	return port == "" || port == claudeCloakFirstPartyHTTPSPort
}

func claudeCloakExistingHeaderValue(h http.Header, name string) string {
	if h == nil {
		return ""
	}
	keys := make([]string, 0, len(h))
	for key := range h {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		for _, value := range h[key] {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return value
			}
		}
	}
	return ""
}

func claudeCloakDeleteAllHeaderForms(h http.Header, name string) {
	if h == nil {
		return
	}
	for key := range h {
		if strings.EqualFold(key, name) {
			delete(h, key)
		}
	}
}
