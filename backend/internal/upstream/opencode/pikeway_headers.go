package opencode

import (
	"net/http"
	"strings"
)

// pikeway_headers.go selects a valid caller or configured agent before normalization.
// Invalid client input may fall back to a valid explicit provider value. Never
// trim control bytes into an accepted header or replace the caller with a fixed
// third-party identity.

func pikewaySelectUserAgent(headers http.Header, read func(string) string) string {
	if read != nil {
		if agent := pikewayUserAgent(read("User-Agent")); agent != "" {
			return agent
		}
	}
	if agent := pikewayUserAgent(headers.Get("User-Agent")); agent != "" {
		return agent
	}
	for name, values := range headers {
		if strings.EqualFold(name, "User-Agent") {
			for _, value := range values {
				if agent := pikewayUserAgent(value); agent != "" {
					return agent
				}
			}
		}
	}
	return "TokenRouter"
}

func pikewayUserAgent(raw string) string {
	for i := range len(raw) {
		if (raw[i] < ' ' && raw[i] != '\t') || raw[i] == 0x7f {
			return ""
		}
	}
	return strings.TrimSpace(raw)
}
