package provider

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pkg/logredact"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/antigravity"
)

func TestAntigravityAccountTrackAdminOrigin(t *testing.T) {
	require.Empty(t, antigravityAccountTrackAdminOrigin(nil))
	require.Empty(t, antigravityAccountTrackAdminOrigin(&provider.Record{}))
	require.Equal(t, "https://proxy.example.com:8443", antigravityAccountTrackAdminOrigin(&provider.Record{
		Credentials: map[string]any{"base_url": "https://proxy.example.com:8443/"},
	}))
	require.Equal(t, "http://127.0.0.1:8085", antigravityAccountTrackAdminOrigin(&provider.Record{
		Extra: map[string]any{"base_url": "http://127.0.0.1:8085/"},
	}))
	require.Empty(t, antigravityAccountTrackAdminOrigin(&provider.Record{
		Credentials: map[string]any{"base_url": "http://public.example.com"},
	}))
}

func TestAntigravitySendWithAccountTrackRedirects(t *testing.T) {
	t.Run("keeps header on Google redirect and strips on untrusted hop", func(t *testing.T) {
		var urls, tracks []string
		var hopDisabled []bool
		do := func(req *http.Request) (*http.Response, error) {
			urls = append(urls, req.URL.String())
			tracks = append(tracks, req.Header.Get(antigravity.AccountTrackHeader))
			hopDisabled = append(hopDisabled, upstream.HTTPUpstreamRedirectsDisabled(req.Context()))
			switch len(urls) {
			case 1:
				resp := antigravityRedirectTestResponse(http.StatusFound, "https://cloudcode-pa.googleapis.com/v1internal:streamGenerateContent")
				return resp, nil
			case 2:
				return antigravityRedirectTestResponse(http.StatusFound, "https://evil.example.com/v1internal:streamGenerateContent"), nil
			default:
				return antigravityRedirectTestResponse(http.StatusOK, ""), nil
			}
		}
		req, err := http.NewRequest(http.MethodPost, "https://proxy.example.com/v1internal:streamGenerateContent", strings.NewReader(`{}`))
		require.NoError(t, err)
		req.Header.Set(antigravity.AccountTrackHeader, antigravity.AccountTrackConsumer)

		resp, err := antigravitySendWithAccountTrackRedirects(do, req)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, 3, len(urls))
		require.Equal(t, []string{antigravity.AccountTrackConsumer, antigravity.AccountTrackConsumer, ""}, tracks)
		require.Equal(t, []bool{true, true, true}, hopDisabled)
		require.False(t, upstream.HTTPUpstreamRedirectsDisabled(req.Context()))
	})

	t.Run("custom redirect target does not inherit header from trusted hop", func(t *testing.T) {
		var tracks []string
		do := func(req *http.Request) (*http.Response, error) {
			tracks = append(tracks, req.Header.Get(antigravity.AccountTrackHeader))
			if len(tracks) == 1 {
				return antigravityRedirectTestResponse(http.StatusFound, "https://proxy.example.com/v1internal:next"), nil
			}
			return antigravityRedirectTestResponse(http.StatusOK, ""), nil
		}
		req, err := http.NewRequest(http.MethodPost, "https://cloudcode-pa.googleapis.com/v1internal:next", nil)
		require.NoError(t, err)
		req.Header.Set(antigravity.AccountTrackHeader, antigravity.AccountTrackConsumer)

		resp, err := antigravitySendWithAccountTrackRedirects(do, req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, []string{antigravity.AccountTrackConsumer, ""}, tracks)
	})

	t.Run("DisableRedirects context bypasses manual following", func(t *testing.T) {
		calls := 0
		do := func(*http.Request) (*http.Response, error) {
			calls++
			return antigravityRedirectTestResponse(http.StatusFound, "https://evil.example.com/v1internal:x"), nil
		}
		ctx := upstream.WithHTTPUpstreamRedirectsDisabled(context.Background())
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://cloudcode-pa.googleapis.com/v1internal:x", nil)
		require.NoError(t, err)
		req.Header.Set(antigravity.AccountTrackHeader, antigravity.AccountTrackConsumer)

		resp, err := antigravitySendWithAccountTrackRedirects(do, req)
		require.NoError(t, err)
		require.Equal(t, http.StatusFound, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, 1, calls)
	})

	t.Run("ten redirect cap returns error", func(t *testing.T) {
		calls := 0
		do := func(*http.Request) (*http.Response, error) {
			calls++
			return antigravityRedirectTestResponse(http.StatusFound, "https://cloudcode-pa.googleapis.com/v1internal:x"), nil
		}
		req, err := http.NewRequest(http.MethodPost, "https://cloudcode-pa.googleapis.com/v1internal:x", nil)
		require.NoError(t, err)
		req.Header.Set(antigravity.AccountTrackHeader, antigravity.AccountTrackConsumer)

		_, err = antigravitySendWithAccountTrackRedirects(do, req)
		require.Error(t, err)
		require.Equal(t, 10, calls)
	})
}

func TestAntigravityRetryBindWiresAccountTrack(t *testing.T) {
	for _, tc := range []struct {
		name        string
		credentials map[string]any
		baseURL     string
		wantTrack   string
	}{
		{
			name: "unified credential sends consumer track to admin origin",
			credentials: map[string]any{
				"oauth_client": "unified",
				"base_url":     "https://proxy.example.com",
			},
			baseURL:   "https://proxy.example.com",
			wantTrack: antigravity.AccountTrackConsumer,
		},
		{
			name:        "legacy credential omits track",
			credentials: map[string]any{"project_id": "proj"},
			baseURL:     "https://proxy.example.com",
			wantTrack:   "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &AntigravityRetry{
				Health:    &provider.AntigravityHealth{},
				BaseURL:   func(*provider.Record) string { return tc.baseURL },
				BodyLimit: func() int64 { return 1 << 20 },
				SafeURL:   logredact.SafeUpstreamURL,
			}
			var gotTracks []string
			record := &provider.Record{
				ID:          77,
				Platform:    capability.PlatformAntigravity,
				Type:        capability.ProviderTypeOAuth,
				Credentials: tc.credentials,
			}
			adapter, input := service.Bind(AntigravityRetryRequest{
				Context:     context.Background(),
				Provider:    record,
				AccessToken: "tok",
				Action:      "streamGenerateContent",
				Body:        []byte(`{"model":"gemini","request":{}}`),
				HandleError: func(int, http.Header, []byte) {},
				Do: func(req *http.Request) (*http.Response, error) {
					gotTracks = append(gotTracks, req.Header.Get(antigravity.AccountTrackHeader))
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(`{"response":{}}`)),
					}, nil
				},
			})
			res, err := adapter.AntigravityRetryLoop(input)
			require.NoError(t, err)
			require.NotNil(t, res)
			require.NoError(t, res.Resp.Body.Close())
			require.Equal(t, []string{tc.wantTrack}, gotTracks)
		})
	}
}

func antigravityRedirectTestResponse(status int, location string) *http.Response {
	h := http.Header{}
	if location != "" {
		h.Set("Location", location)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(`{}`))}
}
