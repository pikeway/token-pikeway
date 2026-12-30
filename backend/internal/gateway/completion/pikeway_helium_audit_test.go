package completion

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_helium_audit_test.go preserves real substitutions while recognizing observed tier/base aliases.

func TestPikewayHeliumAudit(t *testing.T) {
	for _, tc := range []struct {
		sent, response string
		mismatch       bool
	}{
		{"gemini-helium-high", "gemini-4-helium", false},
		{"models/Gemini-Helium-XHIGH", " models/gemini-4-helium ", false},
		{"gemini-4-helium-low", "gemini-helium", false},
		{"gemini-helium-high", "gemini-4-helium-low", true},
		{"gemini-helium", "gemini-4-helium-high", true},
		{"gemini-helium-high", "gemini-4-neon", true},
		{"gemini-helium-high", "gemini-4-helium-eap", true},
		{"gemini-neon-high", "gemini-4-neon", true},
	} {
		got := responseModelMismatch(&Result{UpstreamModel: tc.sent, UpstreamResponseModel: tc.response})
		require.NotNil(t, got)
		require.Equal(t, tc.mismatch, *got, tc.sent+" -> "+tc.response)
	}
}
