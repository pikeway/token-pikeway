package httpclient

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_request_gzip_test.go verifies opt-in compression, replay and integrity exclusions.

func TestPikewayRequestGzipReplay(t *testing.T) {
	body := []byte(`{"text":"` + strings.Repeat("sample ", 4000) + `"}`)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://opencode.ai/zen/v1/chat/completions", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer fixture")
	out := PikewayGzipRequest(req, []string{"opencode.ai"})
	require.NotSame(t, req, out)
	require.Equal(t, "gzip", out.Header.Get("Content-Encoding"))
	require.Empty(t, req.Header.Get("Content-Encoding"))
	wire, err := io.ReadAll(out.Body)
	require.NoError(t, err)
	require.Equal(t, int64(len(wire)), out.ContentLength)
	decoded, err := gzip.NewReader(bytes.NewReader(wire))
	require.NoError(t, err)
	plain, err := io.ReadAll(decoded)
	require.NoError(t, err)
	require.NoError(t, decoded.Close())
	require.Equal(t, body, plain)
	require.NoError(t, out.Body.Close())
	replay, err := out.GetBody()
	require.NoError(t, err)
	again, err := io.ReadAll(replay)
	require.NoError(t, err)
	require.NoError(t, replay.Close())
	require.Equal(t, wire, again)
}

func TestPikewayRequestGzipExclusions(t *testing.T) {
	for _, kind := range []string{"host", "encoded", "signed", "integrity", "query", "stream", "small", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			body := []byte(`{"text":"` + strings.Repeat("x", 20000) + `"}`)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://opencode.ai/zen/v1/chat/completions", bytes.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			hosts := []string{"opencode.ai"}
			switch kind {
			case "host":
				hosts = []string{"other.example"}
			case "encoded":
				req.Header["content-encoding"] = []string{"zstd"}
			case "signed":
				req.Header.Set("Authorization", "AWS4-HMAC-SHA256 fixture")
			case "integrity":
				req.Header.Set("Content-Digest", "fixture")
			case "query":
				req.URL.RawQuery = "signature=fixture"
			case "stream":
				req.GetBody = nil
			case "small":
				req.ContentLength = 100
			case "cancelled":
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				req = req.WithContext(ctx)
			}
			require.Same(t, req, PikewayGzipRequest(req, hosts))
			actual, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, body, actual)
		})
	}
}

func TestPikewayRequestGzipNoGainAndBusy(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	raw := make([]byte, 24000)
	for i := range raw {
		raw[i] = byte(random.Uint32())
	}
	body := []byte(`{"text":"` + base64.StdEncoding.EncodeToString(raw) + `"}`)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://opencode.ai/v1/chat/completions", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	require.Same(t, req, PikewayGzipRequest(req, []string{"opencode.ai"}))
	for i := 0; i < cap(pikewayGzipSlots); i++ {
		pikewayGzipSlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(pikewayGzipSlots); i++ {
			<-pikewayGzipSlots
		}
	}()
	require.Same(t, req, PikewayGzipRequest(req, []string{"opencode.ai"}))
	actual, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, body, actual)
}
