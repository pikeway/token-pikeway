package anthropic

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
)

// pikeway_header_sources_test.go verifies actual writers, including equal-value
// replacements, instead of guessing provenance from equal inbound values.

func TestPikewayHeaderSourcePrecedence(t *testing.T) {
	log := telemetry.NewPikewayOutboundLog()
	req := httptest.NewRequest(http.MethodPost, "https://local.invalid/v1/messages", nil)
	req = req.WithContext(telemetry.WithPikewayOutboundLog(req.Context(), log))
	req.Header.Set("User-Agent", "client/1.0.0")
	telemetry.PikewayHeaderSources(req, "inbound", "user-agent")
	fp := &Fingerprint{UserAgent: "client/1.0.0", StainlessOS: "OtherOS"}
	pikewayApplyFingerprint(req, fp, NewRequestFingerprint(nil))
	ApplyClaudeOAuthHeaderDefaults(req, pikewayDefaultHeaders()["User-Agent"])
	done := telemetry.BeginPikewayOutbound(req, 1, telemetry.PikewayTransportSelection{})
	done(&http.Response{StatusCode: 200}, nil)
	ApplyClaudeCodeMimicHeaders(req, false)
	pikewayApplyHeaderOverrides(req, func(h http.Header) { SetHeaderRaw(h, "X-Stainless-OS", "OverrideOS") })
	done = telemetry.BeginPikewayOutbound(req, 1, telemetry.PikewayTransportSelection{})
	done(&http.Response{StatusCode: 200}, nil)
	out := log.Seal()
	require.Len(t, out.Attempts, 2)
	require.Equal(t, "provider_fingerprint", out.Attempts[0].Sources["user-agent"])
	require.Equal(t, "provider_fingerprint", out.Attempts[0].Sources["x-stainless-os"])
	require.Equal(t, "oauth_default", out.Attempts[0].Sources["x-stainless-lang"])
	require.Equal(t, "cc_default", out.Attempts[1].Sources["user-agent"])
	require.Equal(t, "provider_override", out.Attempts[1].Sources["x-stainless-os"])
	require.Equal(t, []string{"OverrideOS"}, out.Attempts[1].Headers["x-stainless-os"])
	require.NotEqual(t, out.Attempts[0].ConfigRevision, out.Attempts[1].ConfigRevision)
}
