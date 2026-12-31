package openai

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// pikeway_header_validation_test.go checks raw resolver and candidate values before pairing.

func TestPikewayCodexIdentityRejectsControlBeforeTrimming(t *testing.T) {
	t.Cleanup(func() { SetCodexCanonicalUserAgentResolver(nil) })
	for _, raw := range []string{"\ncodex_vscode/0.200.1", "codex_vscode/0.200.1\r", "codex_vscode/0.200.1\x00", "codex_vscode/0.200.1\x7f"} {
		SetCodexCanonicalUserAgentResolver(func() string { return raw })
		require.Equal(t, clientmeta.CodexCLIUserAgent, ConfiguredCodexUserAgent())
		SetCodexCanonicalUserAgentResolver(nil)
		identity := ResolveCodexOutboundIdentity(raw)
		require.Equal(t, clientmeta.CodexDefaultOriginator, identity.Originator)
		require.Equal(t, clientmeta.CodexCLIUserAgent, identity.UserAgent)
		headers := http.Header{"Originator": {"codex_vscode"}, "User-Agent": {"codex_vscode/0.200.1"}}
		EnforceCodexIdentityHeadersWithUA(headers, raw)
		require.Equal(t, clientmeta.CodexCLIUserAgent, headers.Get("User-Agent"))
	}
	SetCodexCanonicalUserAgentResolver(func() string { return " \tcodex_vscode/0.200.1 (Linux)\t " })
	require.Equal(t, "codex_vscode/0.200.1 (Linux)", ConfiguredCodexUserAgent())
}
