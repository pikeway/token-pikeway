package exchange

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	gatewayresponses "github.com/TokenFlux/TokenRouter/internal/gateway/provider/responses"
	gatewaytransport "github.com/TokenFlux/TokenRouter/internal/gateway/provider/transport"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// openai_request_filtered_test.go verifies exchange filtered options and real HTTP
// transport redirect suppression for both filtered legs.

type closeTrackingBody struct {
	io.Reader
	closed *atomic.Int32
}

func (b closeTrackingBody) Close() error {
	b.closed.Add(1)
	return nil
}

func TestConfigureOpenAIRequestFilteredHTTPOptions(t *testing.T) {
	mkProvider := func(baseURL string) *gatewayprovider.ExecutionProvider {
		return gatewayprovider.NewExecutionProvider(&providercore.Record{
			ID: 1, Name: baseURL, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey,
			Status: providercore.StatusActive, Schedulable: true,
			Credentials: map[string]any{"api_key": "k", "base_url": baseURL, "pool_mode": true},
		})
	}
	gin.SetMode(gin.TestMode)
	newCtx := func() *gin.Context {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		return c
	}

	t.Run("absent context keeps ordinary options", func(t *testing.T) {
		baseBuild := func(ctx context.Context, _ []byte) (*http.Request, error) {
			return http.NewRequestWithContext(ctx, http.MethodPost, "https://a.example/v1/responses", strings.NewReader("{}"))
		}
		options := gatewayresponses.HTTPOptions{Exchange: openai.HTTPExchangeOptions{Build: baseBuild}}
		configureOpenAIRequestFilteredHTTPOptions(&OpenAIResponsesExecutor{Output: &OpenAIResponseOutput{}}, newCtx(), context.Background(), mkProvider("https://a.example"), gatewayresponses.HTTPInput{}, &options)
		require.Nil(t, options.RequestFiltered)
		req, err := options.Exchange.Build(context.Background(), nil)
		require.NoError(t, err)
		require.False(t, upstream.HTTPUpstreamRedirectsDisabled(req.Context()))
	})

	t.Run("source leg disables redirects and checks destination", func(t *testing.T) {
		ctx := failover.WithOpenAIRequestFiltered(context.Background(), failover.OpenAIRequestFilteredContext{Hosts: []string{"a.example", "b.example"}})
		c := newCtx()
		options := gatewayresponses.HTTPOptions{}
		targetURL := "https://a.example/v1/responses"
		baseCalls := 0
		var closed atomic.Int32
		options.Exchange.Build = func(reqCtx context.Context, body []byte) (*http.Request, error) {
			baseCalls++
			req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, strings.NewReader(string(body)))
			require.NoError(t, err)
			if req.Body != nil {
				req.Body = closeTrackingBody{Reader: req.Body, closed: &closed}
			}
			return req, nil
		}
		executor := &OpenAIResponsesExecutor{Output: &OpenAIResponseOutput{}}
		configureOpenAIRequestFilteredHTTPOptions(executor, c, ctx, mkProvider("https://a.example"), gatewayresponses.HTTPInput{OriginalModel: "gpt-5.1", Body: []byte(`{"model":"gpt-5.1","input":"hello"}`)}, &options)
		require.NotNil(t, options.RequestFiltered)
		require.False(t, options.RequestFiltered.Alternate)

		req, err := options.Exchange.Build(context.Background(), []byte(`{"model":"gpt-5.1","input":"hello"}`))
		require.NoError(t, err)
		require.True(t, upstream.HTTPUpstreamRedirectsDisabled(req.Context()))
		require.NoError(t, req.Body.Close())

		beforeClose := closed.Load()
		targetURL = "https://other.example/v1/responses"
		_, err = options.Exchange.Build(context.Background(), []byte(`{"model":"gpt-5.1","input":"hello"}`))
		failoverErr, ok := errors.AsType[*failover.UpstreamFailoverError](err)
		require.True(t, ok)
		require.Equal(t, failover.OpenAIRequestFilteredReason, failoverErr.Reason)
		require.Equal(t, failover.NextProviderStop, failoverErr.NextProviderAction)
		require.Equal(t, beforeClose+1, closed.Load(), "rejected request body closed once before return")

		targetURL = "http://a.example/v1/responses"
		_, err = options.Exchange.Build(context.Background(), []byte(`{"model":"gpt-5.1","input":"hello"}`))
		require.Error(t, err)
	})

	t.Run("alternate leg blocks non-replay-safe body before build completes", func(t *testing.T) {
		ctx := failover.WithOpenAIRequestFiltered(context.Background(), failover.OpenAIRequestFilteredContext{
			Hosts: []string{"a.example", "b.example"}, SourceHost: "a.example", Alternate: true,
		})
		c := newCtx()
		executor := &OpenAIResponsesExecutor{Output: &OpenAIResponseOutput{}}
		options := gatewayresponses.HTTPOptions{
			Exchange: openai.HTTPExchangeOptions{Build: func(reqCtx context.Context, body []byte) (*http.Request, error) {
				return http.NewRequestWithContext(reqCtx, http.MethodPost, "https://b.example/v1/responses", bytes.NewReader(body))
			}},
		}
		configureOpenAIRequestFilteredHTTPOptions(executor, c, ctx, mkProvider("https://b.example"), gatewayresponses.HTTPInput{OriginalModel: "gpt-5.1"}, &options)
		require.NotNil(t, options.RequestFiltered)
		require.True(t, options.RequestFiltered.Alternate)

		clean := []byte(`{"model":"gpt-5.1","input":"hello"}`)
		_, err := options.Exchange.Build(context.Background(), clean)
		require.NoError(t, err)

		withTools := []byte(`{"model":"gpt-5.1","input":"hello","tools":[{"type":"image_generation"}]}`)
		_, err = options.Exchange.Build(context.Background(), withTools)
		failoverErr, ok := errors.AsType[*failover.UpstreamFailoverError](err)
		require.True(t, ok)
		require.Equal(t, failover.NextProviderStop, failoverErr.NextProviderAction)
	})

	for _, tc := range []struct {
		name string
		base string
		rf   failover.OpenAIRequestFilteredContext
	}{
		{"alternate same host as source refused", "https://a.example", failover.OpenAIRequestFilteredContext{Hosts: []string{"a.example"}, SourceHost: "a.example", Alternate: true}},
		{"alternate untrusted host refused", "https://untrusted.example", failover.OpenAIRequestFilteredContext{Hosts: []string{"a.example"}, SourceHost: "a.example", Alternate: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := failover.WithOpenAIRequestFiltered(context.Background(), tc.rf)
			c := newCtx()
			executor := &OpenAIResponsesExecutor{Output: &OpenAIResponseOutput{}}
			baseCalls := 0
			options := gatewayresponses.HTTPOptions{Exchange: openai.HTTPExchangeOptions{
				Build: func(reqCtx context.Context, body []byte) (*http.Request, error) {
					baseCalls++
					return http.NewRequestWithContext(reqCtx, http.MethodPost, "https://a.example/v1/responses", bytes.NewReader(body))
				},
			}}
			configureOpenAIRequestFilteredHTTPOptions(executor, c, ctx, mkProvider(tc.base), gatewayresponses.HTTPInput{}, &options)
			_, err := options.Exchange.Build(context.Background(), []byte(`{"model":"gpt-5.1","input":"hello"}`))
			var failoverErr *failover.UpstreamFailoverError
			require.ErrorAs(t, err, &failoverErr)
			require.Equal(t, failover.NextProviderStop, failoverErr.NextProviderAction)
			require.Zero(t, baseCalls, "ineligible alternate never reaches upstream request builder")
		})
	}
}

func TestFilteredRedirectMarkerStopsHTTPClientRedirects(t *testing.T) {
	var targetHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			w.Header().Set("Location", "/target")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	transport := gatewaytransport.New(nil)
	for _, disabled := range []bool{true, false} {
		targetHits.Store(0)
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/start", strings.NewReader(`{}`))
		require.NoError(t, err)
		if disabled {
			req = req.WithContext(upstream.WithHTTPUpstreamRedirectsDisabled(req.Context()))
		}
		resp, err := transport.Do(req, "", 1, 1)
		require.NoError(t, err)
		require.NotNil(t, resp)
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if disabled {
			require.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)
			require.Zero(t, targetHits.Load(), "redirect target must never receive replayed POST")
		} else {
			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.Equal(t, int32(1), targetHits.Load(), "ordinary requests keep following redirects")
		}
	}
}
