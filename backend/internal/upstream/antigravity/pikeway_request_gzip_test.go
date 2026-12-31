package antigravity

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	googlewire "github.com/TokenFlux/TokenRouter/internal/protocol/google"
)

// pikeway_request_gzip_test.go verifies official scope, replay and unchanged custom endpoints.

func TestPikewayAntigravityStreamingGzip(t *testing.T) {
	body := []byte(`{"request":{"contents":[{"parts":[{"text":"` + string(bytes.Repeat([]byte("task "), 8000)) + `"}]}]}}`)
	for _, base := range []string{googlewire.CodeAssistBaseURL, antigravityDailyBaseURL} {
		req, err := NewAPIRequestWithURL(t.Context(), base, "streamGenerateContent", "fixture-token", body)
		require.NoError(t, err)
		require.Equal(t, "gzip", req.Header.Get("Content-Encoding"))
		require.Equal(t, "sse", req.URL.Query().Get("alt"))
		require.Equal(t, "Bearer fixture-token", req.Header.Get("Authorization"))
		compressed, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.NoError(t, req.Body.Close())
		require.Equal(t, int64(len(compressed)), req.ContentLength)
		reader, err := gzip.NewReader(bytes.NewReader(compressed))
		require.NoError(t, err)
		decoded, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
		require.Equal(t, body, decoded)
		for range 2 {
			replay, err := req.GetBody()
			require.NoError(t, err)
			replayed, err := io.ReadAll(replay)
			require.NoError(t, err)
			require.NoError(t, replay.Close())
			require.Equal(t, compressed, replayed)
		}
	}
	for _, tc := range []struct{ base, action string }{
		{googlewire.CodeAssistBaseURL, "generateContent"},
		{"https://relay.example.test", "streamGenerateContent"},
		{"https://cloudcode-pa.googleapis.com.example.test", "streamGenerateContent"},
		{"http://cloudcode-pa.googleapis.com", "streamGenerateContent"},
		{"https://cloudcode-pa.googleapis.com:444", "streamGenerateContent"},
	} {
		req, err := NewAPIRequestWithURL(t.Context(), tc.base, tc.action, "fixture-token", body)
		require.NoError(t, err)
		require.Empty(t, req.Header.Get("Content-Encoding"))
		require.NoError(t, req.Body.Close())
	}
}

func TestPikewayAntigravityGzipAdmission(t *testing.T) {
	body := bytes.Repeat([]byte("compressible "), 2000)
	for range cap(pikewayRequestGzipSlots) {
		pikewayRequestGzipSlots <- struct{}{}
	}
	req, err := NewAPIRequestWithURL(t.Context(), googlewire.CodeAssistBaseURL, "streamGenerateContent", "fixture-token", body)
	for range cap(pikewayRequestGzipSlots) {
		<-pikewayRequestGzipSlots
	}
	require.NoError(t, err)
	require.Empty(t, req.Header.Get("Content-Encoding"))
	require.NoError(t, req.Body.Close())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req, err = NewAPIRequestWithURL(ctx, googlewire.CodeAssistBaseURL, "streamGenerateContent", "fixture-token", body)
	require.NoError(t, err)
	require.Empty(t, req.Header.Get("Content-Encoding"))
	require.NoError(t, req.Body.Close())
	req, err = NewAPIRequestWithURL(t.Context(), googlewire.CodeAssistBaseURL, "streamGenerateContent", "fixture-token", []byte(`{}`))
	require.NoError(t, err)
	require.Empty(t, req.Header.Get("Content-Encoding"))
	require.NoError(t, req.Body.Close())
}
