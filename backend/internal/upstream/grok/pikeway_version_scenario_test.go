package grok

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_version_scenario_test.go covers cli_identity.go, responses_request.go and
// transport_fallback.go so dispatch cannot silently replace a builder-accepted version.

func TestPikewayGrokVersionContractAcrossRequestStages(t *testing.T) {
	for _, version := range []string{"", "0.2.95", "1.0.13", CLIClientVersion, "9.0.0-alpha.1", "9.0.0", "9.0.0+build", "v9.0.0", "9.0.0\nInjected: value"} {
		t.Run(version, func(t *testing.T) {
			setGrokTestOverride(t, "CLIVersion", version)
			require.Equal(t, IsTransportCLIVersionSupported(version), IsSupportedCLIVersion(version))
			headers := make(http.Header)
			ApplyCLIHeaders(headers)
			selected := headers.Get("X-Grok-Client-Version")
			require.Equal(t, ResolveCLIVersion(), selected)
			req, err := http.NewRequest(http.MethodPost, "https://cli-chat-proxy.grok.com/v1/responses", nil)
			require.NoError(t, err)
			req.Header = headers.Clone()
			ApplyTransportCLIHeaders(req)
			require.Equal(t, selected, req.Header.Get("X-Grok-Client-Version"))
			require.Equal(t, headers.Get("User-Agent"), req.UserAgent())
			probe, err := http.NewRequest(http.MethodGet, "https://cli-chat-proxy.grok.com/v1/models", nil)
			require.NoError(t, err)
			ApplyCLIProxyHeaders(probe)
			require.Equal(t, selected, probe.Header.Get("X-Grok-Client-Version"))
			require.Equal(t, req.UserAgent(), probe.UserAgent())
			for _, h := range []http.Header{headers, req.Header, probe.Header} {
				require.Equal(t, "grok-pager", h.Get("x-grok-client-identifier"))
				require.Equal(t, "interactive", h.Get("x-grok-client-mode"))
			}
			for _, h := range []http.Header{req.Header, probe.Header} {
				require.Equal(t, "authenticate-response", h.Get("x-authenticateresponse"))
				require.Equal(t, CLITokenAuth, h.Get("X-XAI-Token-Auth"))
			}
		})
	}
}
