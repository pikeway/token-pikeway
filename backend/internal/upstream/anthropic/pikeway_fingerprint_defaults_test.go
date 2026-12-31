package anthropic

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_fingerprint_defaults_test.go verifies startup defaults through cache creation and repair.

func TestPikewayFingerprintDefaultsFollowStartupVersion(t *testing.T) {
	previous := CLIVersion()
	t.Cleanup(func() { ConfigureCLIVersion(previous) })
	for _, version := range []string{"3.0.0", ""} {
		ConfigureCLIVersion(version)
		want := "claude-cli/" + CLIVersion() + " (external, cli)"
		require.Equal(t, want, DefaultHeaders["User-Agent"])
		require.Equal(t, want, DefaultFingerprint.UserAgent)
		for _, cached := range []*Fingerprint{nil, {ClientID: "existing-client", UserAgent: "malformed"}} {
			cache := &stubIdentityCache{fingerprint: cached}
			fp, err := NewRequestFingerprint(cache).GetOrCreateFingerprint(t.Context(), 21, http.Header{})
			require.NoError(t, err)
			require.Equal(t, want, fp.UserAgent)
			require.Equal(t, want, cache.lastSet.UserAgent)
			if cached != nil {
				require.Equal(t, "existing-client", fp.ClientID)
			}
		}
	}
}
