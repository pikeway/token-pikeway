package anthropic

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// pikeway_cloak_helper_id_test.go checks exact first-party host matching and helper request ID attachment rules.

func TestPikewayClaudeCloakShouldAttachHelperRequestID(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://api.anthropic.com/v1/messages?beta=true", true},
		{"https://api.anthropic.com", true},
		{"https://API.ANTHROPIC.COM/V1/messages", true},
		{"https://api.anthropic.com:443/v1/messages", true},
		{"  https://api.anthropic.com/v1/messages  ", true},
		{"http://api.anthropic.com/v1/messages", false},
		{"https://api.anthropic.com./v1/messages", false},
		{"https://api.anthropic.com:8443/v1/messages", false},
		{"https://api.anthropic.com:0/v1/messages", false},
		{"https://sub.api.anthropic.com/v1/messages", false},
		{"https://api.anthropic.com.evil.example/v1/messages", false},
		{"https://evil-api.anthropic.com/v1/messages", false},
		{"https://user:pass@api.anthropic.com/v1/messages", false},
		{"https://user@api.anthropic.com/v1/messages", false},
		{"api.anthropic.com/v1/messages", false},
		{"", false},
		{"not a url", false},
		{"://broken", false},
	} {
		require.Equal(t, tc.want, ShouldAttachClaudeHelperRequestID(tc.url), tc.url)
	}
}

func TestPikewayClaudeCloakApplyHelperRequestID(t *testing.T) {
	const nativeID = "66666666-7777-4888-8999-aaaaaaaaaaaa"

	newReq := func(t *testing.T, rawURL string, hdr http.Header) *http.Request {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, rawURL, nil)
		require.NoError(t, err)
		req.Header = hdr
		return req
	}

	// First-party helper without caller ID gets a fresh UUIDv4.
	req := newReq(t, "https://api.anthropic.com/v1/messages?beta=true", http.Header{})
	ApplyClaudeHelperRequestID(req, true)
	got := GetHeaderRaw(req.Header, "x-client-request-id")
	_, err := uuid.Parse(got)
	require.NoError(t, err, "expected generated UUID, got %q", got)
	require.Contains(t, req.Header, "x-client-request-id")

	// Custom base helper without caller ID stays absent (including pre-synthesized ID when incoming headers given).
	for _, hdr := range []http.Header{
		{},
		nil,
		{"x-client-request-id": {"synthesized-by-mimic-stage"}},
	} {
		req = newReq(t, "https://gateway.example.com/v1/messages", hdr)
		if len(hdr) > 0 {
			ApplyClaudeHelperRequestID(req, true, http.Header{})
			require.NotContains(t, req.Header, "x-client-request-id")
		} else {
			ApplyClaudeHelperRequestID(req, true)
			require.Empty(t, claudeCloakExistingHeaderValue(req.Header, "x-client-request-id"))
		}
	}

	// Custom base helper that arrived with caller ID keeps it (2-arg and explicit incoming modes).
	req = newReq(t, "https://gateway.example.com/v1/messages", http.Header{"X-Client-Request-Id": {nativeID}})
	ApplyClaudeHelperRequestID(req, true)
	require.Equal(t, nativeID, GetHeaderRaw(req.Header, "x-client-request-id"))

	synthReq := newReq(t, "https://gateway.example.com/v1/messages", http.Header{"X-Client-Request-Id": {"synthesized-uuid"}})
	ApplyClaudeHelperRequestID(synthReq, true, http.Header{"x-client-request-id": {nativeID}})
	require.Equal(t, nativeID, GetHeaderRaw(synthReq.Header, claudeCloakRequestIDHeader))

	// Non-helper on custom base is untouched, while non-helper on first-party gets a request ID.
	nonHelperCustom := newReq(t, "https://gateway.example.com/v1/messages", http.Header{})
	ApplyClaudeHelperRequestID(nonHelperCustom, false)
	require.Empty(t, claudeCloakExistingHeaderValue(nonHelperCustom.Header, "x-client-request-id"))

	nonHelperFirstParty := newReq(t, "https://api.anthropic.com/v1/messages", nil)
	ApplyClaudeHelperRequestID(nonHelperFirstParty, false)
	_, err = uuid.Parse(GetHeaderRaw(nonHelperFirstParty.Header, "x-client-request-id"))
	require.NoError(t, err)

	require.NotPanics(t, func() { ApplyClaudeHelperRequestID(nil, true) })
}
