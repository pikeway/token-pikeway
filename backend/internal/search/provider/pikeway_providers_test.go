package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/search"
	"github.com/TokenFlux/TokenRouter/internal/search/contract"
	"github.com/TokenFlux/TokenRouter/internal/search/rediscache"
)

// pikeway_providers_test.go exercises Exa and SearchApi through local HTTP fixtures
// and the existing Manager, Redis reservation, and cancellation contracts.

type pikewayFixtureTransport struct {
	base      *url.URL
	transport http.RoundTripper
}

type pikewayFixtureExecutor struct {
	*Executor
	client *http.Client
	calls  atomic.Int64
}

func (p pikewayFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	u := *req.URL
	u.Scheme, u.Host = p.base.Scheme, p.base.Host
	copy.URL = &u
	return p.transport.RoundTrip(copy)
}

func (p *pikewayFixtureExecutor) Search(ctx context.Context, cfg contract.ProviderConfig, req contract.SearchRequest) (*contract.SearchResponse, error) {
	p.calls.Add(1)
	adapter, err := p.buildProvider(cfg, p.client)
	if err != nil {
		return nil, err
	}
	return adapter.Search(ctx, req)
}

func pikewayFixtureClient(t *testing.T, handler http.HandlerFunc) *http.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	base, err := url.Parse(server.URL)
	require.NoError(t, err)
	client := server.Client()
	client.Transport = pikewayFixtureTransport{base: base, transport: client.Transport}
	client.Timeout = 5 * time.Second
	return client
}

func TestPikewaySupplierHTTP(t *testing.T) {
	for _, supplier := range []string{contract.ProviderTypeExa, contract.ProviderTypeSearchAPI} {
		for _, count := range []int{0, 1, 9} {
			t.Run(fmt.Sprintf("%s/count=%d", supplier, count), func(t *testing.T) {
				query := "weather & science + 测试"
				client := pikewayFixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
					require.NotContains(t, r.URL.String(), "fixture-secret")
					if supplier == contract.ProviderTypeExa {
						require.Equal(t, "api.exa.ai", r.Host)
						require.Equal(t, http.MethodPost, r.Method)
						require.Equal(t, "/search", r.URL.Path)
						require.Equal(t, "fixture-secret", r.Header.Get("X-API-Key"))
						require.Equal(t, "application/json", r.Header.Get("Content-Type"))
						var payload map[string]any
						require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
						wantCount := count
						if wantCount <= 0 {
							wantCount = contract.DefaultMaxResults
						}
						require.Equal(t, map[string]any{"query": query, "numResults": float64(wantCount), "contents": map[string]any{"highlights": true}}, payload)
						_, _ = io.WriteString(w, `{"results":[{"url":"https://example.test/one","title":"One","publishedDate":"2026-12-01","highlights":["a","b"]},{"url":"https://example.test/two","title":"Two"}]}`)
					} else {
						require.Equal(t, "www.searchapi.io", r.Host)
						require.Equal(t, http.MethodGet, r.Method)
						require.Equal(t, "/api/v1/search", r.URL.Path)
						require.Equal(t, url.Values{"engine": {"google"}, "q": {query}}, r.URL.Query())
						require.Equal(t, "Bearer fixture-secret", r.Header.Get("Authorization"))
						require.Equal(t, "application/json", r.Header.Get("Accept"))
						_, _ = io.WriteString(w, `{"organic_results":[{"link":"https://example.test/one","title":"One","snippet":"a\nb","date":"2026-12-01"},{"link":"https://example.test/two","title":"Two"}]}`)
					}
				})
				adapter, err := NewExecutor().buildProvider(contract.ProviderConfig{Type: supplier, APIKey: "fixture-secret"}, client)
				require.NoError(t, err)
				require.Equal(t, supplier, adapter.Name())
				response, err := adapter.Search(context.Background(), contract.SearchRequest{Query: query, MaxResults: count})
				require.NoError(t, err)
				require.Equal(t, query, response.Query)
				wantLength := 2
				if supplier == contract.ProviderTypeSearchAPI && count == 1 {
					wantLength = 1
				}
				require.Len(t, response.Results, wantLength)
				require.Equal(t, contract.SearchResult{URL: "https://example.test/one", Title: "One", Snippet: "a\nb", PageAge: "2026-12-01"}, response.Results[0])
				if wantLength == 2 {
					require.Empty(t, response.Results[1].Snippet)
				}
			})
		}
	}
}

func TestPikewaySupplierFailuresAndEmptyResults(t *testing.T) {
	for _, supplier := range []string{contract.ProviderTypeExa, contract.ProviderTypeSearchAPI} {
		for _, scenario := range []struct {
			name      string
			status    int
			body      string
			wantError string
		}{
			{"empty", 200, `{}`, ""},
			{"status", 401, "fixture-secret supplier diagnostic", "status 401"},
			{"invalid", 200, `fixture-secret`, "invalid response JSON"},
			{"oversized", 200, `{}` + strings.Repeat(" ", maxResponseSize), "size limit"},
		} {
			t.Run(supplier+"/"+scenario.name, func(t *testing.T) {
				client := pikewayFixtureClient(t, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(scenario.status)
					_, _ = io.WriteString(w, scenario.body)
				})
				adapter, err := NewExecutor().buildProvider(contract.ProviderConfig{Type: supplier, APIKey: "fixture-secret"}, client)
				require.NoError(t, err)
				response, err := adapter.Search(context.Background(), contract.SearchRequest{Query: "fixture"})
				if scenario.wantError == "" {
					require.NoError(t, err)
					require.NotNil(t, response.Results)
					require.Empty(t, response.Results)
				} else {
					require.ErrorContains(t, err, scenario.wantError)
					require.NotContains(t, err.Error(), "fixture-secret")
				}
			})
		}
	}
	for _, message := range []string{pikewaySearchAPINoResults, "invalid fixture-secret"} {
		t.Run(message, func(t *testing.T) {
			client := pikewayFixtureClient(t, func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": message})
			})
			response, err := NewPikewaySearchAPIProvider("fixture-secret", client).Search(context.Background(), contract.SearchRequest{Query: "empty"})
			if message == pikewaySearchAPINoResults {
				require.NoError(t, err)
				require.Empty(t, response.Results)
			} else {
				require.ErrorContains(t, err, "supplier reported an error")
				require.NotContains(t, err.Error(), "fixture-secret")
			}
		})
	}
}

func TestPikewaySupplierRedirects(t *testing.T) {
	for _, supplier := range []string{contract.ProviderTypeExa, contract.ProviderTypeSearchAPI} {
		t.Run(supplier, func(t *testing.T) {
			var redirected atomic.Int64
			destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				redirected.Add(1)
				_, _ = io.WriteString(w, `{}`)
			}))
			defer destination.Close()
			client := pikewayFixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, destination.URL+"/redirected", http.StatusTemporaryRedirect)
			})
			adapter, err := NewExecutor().buildProvider(contract.ProviderConfig{Type: supplier, APIKey: "fixture-secret"}, client)
			require.NoError(t, err)
			_, err = adapter.Search(context.Background(), contract.SearchRequest{Query: "fixture"})
			require.ErrorContains(t, err, "status 307")
			require.Zero(t, redirected.Load())
			require.Nil(t, client.CheckRedirect, "request policy must not mutate pooled clients")
		})
	}
}

func TestPikewaySupplierInvalidProxy(t *testing.T) {
	for _, supplier := range []string{contract.ProviderTypeExa, contract.ProviderTypeSearchAPI} {
		_, err := NewExecutor().Search(context.Background(), contract.ProviderConfig{Type: supplier, APIKey: "fixture", ProxyURL: "://invalid"}, contract.SearchRequest{Query: "fixture"})
		require.ErrorContains(t, err, "invalid proxy URL")
	}
}

func TestPikewaySupplierReservations(t *testing.T) {
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	pikewaySupplierReservationScenarios(t, rdb)
}

func pikewaySupplierReservationScenarios(t *testing.T, rdb *redis.Client) {
	t.Helper()
	for _, supplier := range []string{contract.ProviderTypeExa, contract.ProviderTypeSearchAPI} {
		for _, scenario := range []string{"success", "failure", "cancel", "quota"} {
			t.Run(supplier+"/"+scenario, func(t *testing.T) {
				require.NoError(t, rdb.FlushDB(context.Background()).Err())
				entered := make(chan struct{}, 4)
				release := make(chan struct{})
				defer close(release)
				client := pikewayFixtureClient(t, func(w http.ResponseWriter, _ *http.Request) {
					entered <- struct{}{}
					if scenario == "cancel" || scenario == "quota" {
						<-release
					}
					if scenario == "failure" {
						w.WriteHeader(503)
						return
					}
					_, _ = io.WriteString(w, `{}`)
				})
				executor := &pikewayFixtureExecutor{Executor: NewExecutor(), client: client}
				anchor := time.Now().AddDate(0, 0, -1).Unix()
				work := search.NewWorkGroup()
				manager := search.NewManager([]contract.ProviderConfig{{Type: supplier, APIKey: "fixture", QuotaLimit: 1, SubscribedAt: &anchor}}, rediscache.New(rdb), executor, work)
				defer manager.Retire()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					_, _, err := manager.SearchWithBestProvider(ctx, contract.SearchRequest{Query: "fixture"})
					done <- err
				}()
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("fixture did not receive request")
				}
				if scenario == "cancel" || scenario == "quota" {
					used, err := manager.GetUsage(context.Background(), supplier)
					require.NoError(t, err)
					require.Equal(t, int64(1), used)
					if scenario == "quota" {
						_, _, err := manager.SearchWithBestProvider(context.Background(), contract.SearchRequest{Query: "second"})
						require.Error(t, err)
						require.Equal(t, int64(1), executor.calls.Load())
					}
					cancel()
				}
				err := <-done
				if scenario == "success" {
					require.NoError(t, err)
				} else {
					require.Error(t, err)
				}
				if scenario == "cancel" || scenario == "quota" {
					require.ErrorIs(t, err, context.Canceled)
				}
				used, err := manager.GetUsage(context.Background(), supplier)
				require.NoError(t, err)
				if scenario == "success" {
					require.Equal(t, int64(1), used)
					ttl, err := rdb.TTL(context.Background(), "websearch:quota:"+supplier).Result()
					require.NoError(t, err)
					require.Greater(t, ttl, 20*24*time.Hour)
					require.Less(t, ttl, 33*24*time.Hour)
				} else {
					require.Zero(t, used)
				}
				require.NoError(t, work.Stop(context.Background()))
			})
		}
	}
}

func TestPikewaySearchAPIFailover(t *testing.T) {
	client := pikewayFixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "www.searchapi.io" {
			_, _ = io.WriteString(w, `{"error":"invalid credential"}`)
			return
		}
		_, _ = io.WriteString(w, `{"results":[{"title":"fallback"}]}`)
	})
	executor := &pikewayFixtureExecutor{Executor: NewExecutor(), client: client}
	manager := search.NewManager([]contract.ProviderConfig{{Type: contract.ProviderTypeSearchAPI, APIKey: "fixture"}, {Type: contract.ProviderTypeExa, APIKey: "fixture"}}, nil, executor, nil)
	defer manager.Retire()
	response, supplier, err := manager.SearchWithBestProvider(context.Background(), contract.SearchRequest{Query: "fixture"})
	require.NoError(t, err)
	require.Equal(t, contract.ProviderTypeExa, supplier)
	require.Equal(t, "fallback", response.Results[0].Title)
	require.Equal(t, int64(2), executor.calls.Load())
}
