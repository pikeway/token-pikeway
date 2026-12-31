package opencode

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_headers_test.go verifies raw UA rejection without changing valid caller priority.

func TestPikewayOpenCodeUserAgentValidation(t *testing.T) {
	for _, tc := range []struct{ caller, configured, want string }{
		{" \tcaller/2\t ", "configured/1", "caller/2"},
		{"\ncaller/2", "configured/1", "configured/1"},
		{"caller/2\r", "configured/1", "configured/1"},
		{"caller/2\x00", "configured/1", "configured/1"},
		{"caller/2\x7f", "configured/1", "configured/1"},
		{"", "\nconfigured/1", "TokenRouter"},
		{"", " configured/1 ", "configured/1"},
		{"", "", "TokenRouter"},
	} {
		headers := http.Header{"user-agent": {tc.configured}}
		ApplyHeaders(headers, "fixture-key", func(name string) string {
			if name == "User-Agent" {
				return tc.caller
			}
			return ""
		})
		require.Equal(t, tc.want, headers.Get("User-Agent"))
		require.Equal(t, "Bearer fixture-key", headers.Get("Authorization"))
		count := 0
		for name := range headers {
			if strings.EqualFold(name, "User-Agent") {
				count++
			}
		}
		require.Equal(t, 1, count)
	}
}
