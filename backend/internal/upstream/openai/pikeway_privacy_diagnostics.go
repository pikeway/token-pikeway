package openai

import "strings"

// pikeway_privacy_diagnostics.go recognizes upstream challenge responses for
// reporting a blocked preference update without changing or retrying the request.
// This diagnostic is independent of Sub2API 9eb120dd40's transport changes.

func pikewayPrivacyChallenge(mitigated, body string) bool {
	return strings.EqualFold(strings.TrimSpace(mitigated), "challenge") ||
		strings.Contains(body, "cloudflare") || strings.Contains(body, "cf-") ||
		strings.Contains(body, "Just a moment")
}
