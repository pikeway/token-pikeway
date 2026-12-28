package anthropic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSendOAuthRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		require.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		require.Equal(t, "token-pikeway", r.Header.Get("User-Agent"))
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, r.Method+" "+string(body))
	}))
	defer server.Close()
	for body, want := range map[string]string{"": "GET ", `{"a":1}`: `POST {"a":1}`} {
		status, reply, err := sendOAuthRequest(t.Context(), server.Client(), server.URL, "tok", []byte(body))
		require.NoError(t, err)
		require.Equal(t, http.StatusTeapot, status)
		require.Equal(t, want, string(reply))
	}
}
