package openai

import (
	"net/url"
	"strings"
)

// official_endpoint.go recognizes OpenAI's own platform API.

// IsOfficialAPIEndpoint reports whether raw addresses api.openai.com over
// HTTPS. A blank base selects that host by default. A relay that only mentions
// the name in its path, query or user part does not match.
func IsOfficialAPIEndpoint(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	parsed, err := url.Parse(raw)
	return err == nil && strings.EqualFold(parsed.Scheme, "https") && parsed.User == nil &&
		strings.EqualFold(parsed.Hostname(), "api.openai.com")
}
