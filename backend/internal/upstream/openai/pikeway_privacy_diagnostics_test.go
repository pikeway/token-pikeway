package openai

import "testing"

// pikeway_privacy_diagnostics_test.go verifies header-only challenge recognition
// and the existing diagnostic body fallbacks without changing transport identity.

func TestPikewayPrivacyChallenge(t *testing.T) {
	for _, tc := range []struct {
		name, header, body string
		want               bool
	}{
		{"header only", "challenge", "blocked", true},
		{"trimmed header", " Challenge \t", "", true},
		{"body fallback", "", "Just a moment", true},
		{"vendor fallback", "", "cloudflare error", true},
		{"ordinary rejection", "", "permission denied", false},
		{"other mitigation", "other", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pikewayPrivacyChallenge(tc.header, tc.body); got != tc.want {
				t.Fatalf("challenge = %v, want %v", got, tc.want)
			}
		})
	}
}
