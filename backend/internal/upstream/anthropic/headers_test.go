package anthropic

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestForwardedAcceptEncodingIsSentOnce requires net/http to recognize the
// forwarded client value instead of adding a second Accept-Encoding header.
func TestForwardedAcceptEncodingIsSentOnce(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Values("Accept-Encoding") }))
	defer server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	AddHeaderRaw(req.Header, ResolveWireCasing("Accept-Encoding"), "gzip, br")
	resp, err := server.Client().Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, []string{"gzip, br"}, got)
}
