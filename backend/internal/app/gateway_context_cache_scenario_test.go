package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	keytestkit "github.com/TokenFlux/TokenRouter/internal/apikey/testkit"
	"github.com/TokenFlux/TokenRouter/internal/app/lifecycle"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	billingtestkit "github.com/TokenFlux/TokenRouter/internal/billing/testkit"
	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/gateway/admission"
	"github.com/TokenFlux/TokenRouter/internal/gateway/contextcache"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	"github.com/TokenFlux/TokenRouter/internal/gateway/promptpolicy"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/selection"
	gatewaytestkit "github.com/TokenFlux/TokenRouter/internal/gateway/testkit"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

const contextCacheRequest = `{"model":"models/gemini-3.8-flash","displayName":"book","ttl":"3600s","contents":[{"role":"user","parts":[{"text":"long text"}]}]}`

// gateway_context_cache_test.go drives explicit Gemini caches through the
// assembled routes: creation, use, extension, deletion, and their charges.

// contextCacheRows keeps entries in memory with the store's ownership rules.
type contextCacheRows struct {
	mu      sync.Mutex
	entries []*contextcache.Entry
	locked  map[int64]bool
}

// contextCacheHolds records reservations against the payer's balance.
type contextCacheHolds struct{ limit float64 }

type contextCacheCall struct {
	provider     int64
	method, path string
	body         string
}

// contextCacheGoogle answers for Google without a network connection.
type contextCacheGoogle struct {
	httpclient.UpstreamTransport
	mu     sync.Mutex
	calls  []contextCacheCall
	answer func(contextCacheCall) (int, string)
}

type contextCacheLab struct {
	t      *testing.T
	router *gin.Engine
	google *contextCacheGoogle
	rows   *contextCacheRows
	logs   *gatewaytestkit.UsageLogStore
	funds  *gatewaytestkit.SettlementStore
	key    *apikey.APIKey
}

func (s *contextCacheRows) Create(_ context.Context, e *contextcache.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.ID, e.CreatedAt, e.UpdatedAt = int64(len(s.entries)+1), time.Now(), time.Now()
	s.entries = append(s.entries, new(*e))
	return nil
}

func (s *contextCacheRows) Get(_ context.Context, key, group int64, id string) (*contextcache.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.PublicID == id && e.APIKeyID == key && e.GroupID == group {
			return new(*e), nil
		}
	}
	return nil, contextcache.ErrNotFound
}

func (s *contextCacheRows) List(_ context.Context, key, group, before int64, limit int) ([]*contextcache.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*contextcache.Entry
	for _, e := range slices.Backward(s.entries) {
		if e.APIKeyID == key && e.GroupID == group && (before <= 0 || e.ID < before) && len(out) < limit {
			out = append(out, new(*e))
		}
	}
	return out, nil
}

func (s *contextCacheRows) Lock(_ context.Context, e *contextcache.Entry, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked[e.ID] {
		return false, nil
	}
	s.locked[e.ID] = true
	return true, nil
}

func (s *contextCacheRows) Unlock(_ context.Context, e *contextcache.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, row := range s.entries {
		if row.ID == e.ID {
			row.ExpireTime = e.ExpireTime
		}
	}
	delete(s.locked, e.ID)
	return nil
}

func (s *contextCacheRows) Delete(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = slices.DeleteFunc(s.entries, func(e *contextcache.Entry) bool { return e.ID == id })
	return nil
}

func (h contextCacheHolds) Reserve(_ context.Context, _, _ string, amount, limit float64, _ time.Duration, _ bool) (billing.CostHoldReserveResult, error) {
	return billing.CostHoldReserveResult{Allowed: amount <= min(limit, h.limit), Reserved: amount}, nil
}

func (contextCacheHolds) HeldByOthers(context.Context, string, string) (float64, error) {
	return 0, nil
}
func (contextCacheHolds) Release(context.Context, string, string) error { return nil }

func (g *contextCacheGoogle) Do(r *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	call := contextCacheCall{provider: id, method: r.Method, path: r.URL.Path, body: string(body)}
	g.mu.Lock()
	g.calls = append(g.calls, call)
	g.mu.Unlock()
	status, answer := g.answer(call)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(answer)), Request: r}, nil
}

func newContextCacheLab(t *testing.T, affordable float64) *contextCacheLab {
	groupID := int64(82)
	group := &routing.Group{ID: groupID, Hydrated: true, Status: "active", RateMultiplier: 2, AllowedProtocols: []protocol.ProtocolID{protocol.ProtocolGeminiGenerateContent}}
	cfg := &config.Config{}
	cfg.Billing.FallbackRateMultiplier = 1
	cfg.Gateway.Failover.MaxProviderSwitches = 2
	record := func(id int64, credentials map[string]any) gatewayprovider.ExecutionProvider {
		return *gatewayprovider.NewExecutionProvider(&provider.Record{
			ID: id, Name: "gemini", Platform: capability.PlatformGemini, Type: capability.ProviderTypeAPIKey, Status: "active",
			Schedulable: true, Concurrency: 5, Priority: int(id), GroupIDs: []int64{groupID}, Credentials: credentials,
		})
	}
	providers := &mixedHTTPProviders{values: []gatewayprovider.ExecutionProvider{
		// A relay is preferred by priority but cannot hold a cache.
		record(90, map[string]any{"api_key": "relay", "base_url": "https://relay.example.org", "provider_type": "third_party", "upstream_protocols": []string{string(protocol.ProtocolGeminiGenerateContent)}}),
		record(91, map[string]any{"api_key": "first"}),
		record(92, map[string]any{"api_key": "second"}),
	}}
	user := &identity.User{ID: 83, Balance: 100, Status: "active", Concurrency: 5}
	lab := &contextCacheLab{
		t: t, google: &contextCacheGoogle{}, rows: &contextCacheRows{locked: map[int64]bool{}},
		logs: &gatewaytestkit.UsageLogStore{Inserted: true}, funds: &gatewaytestkit.SettlementStore{},
		key: &apikey.APIKey{ID: 84, Key: "client-secret", Status: "active", UserID: user.ID, User: user, GroupID: &groupID, Group: group, BillingMode: "balance"},
	}
	keys := keytestkit.NewService(&openCodeHTTPKeys{key: lab.key}, nil, nil, nil, nil, nil, cfg)
	t.Cleanup(keys.Stop)
	eligibility := newBillingEligibilityFixture(cfg)
	t.Cleanup(eligibility.Stop)
	funding := newFundingAdmissionFixture(eligibility, cfg)
	concurrency := scheduler.NewConcurrencyService(&fakeConcurrencyCache{})
	activity := &gatewayRequestActivity{Operations: lifecycle.NewOperations("gemini-context-cache")}
	planner := gatewayprovider.NewRoutePlanner(nil)
	calculator := billingtestkit.Calculator(nil, map[string]*pricing.ModelPricing{"gemini-3.8-flash": {InputPricePerToken: 1e-6, OutputPricePerToken: 2e-6}})
	prices := billingtestkit.ResolverWithCards(t, calculator, nil)
	recording := gatewaytestkit.NewRecording(lab.logs, lab.funds, nil, false)
	recording.Options.DefaultMultiplier = 1
	recording.Dependencies.Calculator = calculator
	recording.Dependencies.Prices = prices
	recorders := GatewayCompletionRecorders{Forward: recording.Core(nil), OpenAI: recording.Core(nil)}

	middleware := provideGatewayRouteMiddleware(provideAPIKeyAuth(keys, nil, cfg), keys, nil, nil, cfg, nil, nil, nil, nil, nil, nil)
	choices := selection.NewGeneric(selection.GenericDependencies{Reads: selection.Reads{Providers: providers}, Shared: selection.Shared{Concurrency: concurrency}}, selection.DefaultOptions())
	resources := provideOpenAIHTTPResources(concurrency, cfg)
	runtime := provideGeminiForward(providers, nil, nil, nil, lab.google, nil, cfg, activity, nil, provideGeminiToolCalls())
	unified := &gatewayexchange.UnifiedTextExecutor{Gemini: provideGeminiExecutor(runtime), Pricing: &admission.ModelPricing{Resolver: prices}}
	compat := selection.NewCompatible(selection.CompatibleDependencies{Generic: choices, Reads: selection.Reads{Providers: providers}, Shared: selection.Shared{Concurrency: concurrency}}, selection.DefaultOptions())
	common := provideTransportBindings(nil, keys, resources, nil, nil, nil, recorders, nil, nil, compat, unified)
	caches := contextcache.NewCaches(lab.rows)
	text := provideTextHTTP(nil, funding, keys, resources, nil, nil, nil, (*promptpolicy.Service)(nil), cfg, provideTextAttemptBindings(common, compat, choices, unified, nil, nil, nil), activity, planner, nil, nil, nil, provideGeminiServices(choices, resources, caches))
	op := provideOperationAdmission(common, nil, keys, funding, resources, planner, cfg, activity)
	op.Dependencies.Gateway = true
	guard := admission.NewAPICostGuard(billing.NewCostHoldManager(contextCacheHolds{affordable}, eligibility, time.Minute, nil), billing.NewCostGuardSettingsRuntime(nil, nil))
	handler := provideContextCacheHTTP(op, common, caches, runtime, guard)

	lab.router = gin.New()
	lab.router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), telemetry.RequestID, "request"))
	}, middleware.GoogleAPIKeyAuth, middleware.RequireGroupGoogle, gatewayhttp.NewRouteGuards(middleware).RequireGroupClientProtocol(protocol.ProtocolGeminiGenerateContent, gatewayhttp.GroupClientProtocolErrorGoogle))
	lab.router.POST("/v1beta/models/*modelAction", text.GeminiV1BetaModels)
	lab.router.POST("/v1beta/cachedContents", handler.Create)
	lab.router.GET("/v1beta/cachedContents", handler.List)
	lab.router.GET("/v1beta/cachedContents/:id", handler.Get)
	lab.router.PATCH("/v1beta/cachedContents/:id", handler.Update)
	lab.router.DELETE("/v1beta/cachedContents/:id", handler.Delete)
	return lab
}

func (l *contextCacheLab) send(method, path, body string, status int) string {
	l.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("x-goog-api-key", "client-secret")
	response := httptest.NewRecorder()
	l.router.ServeHTTP(response, request)
	require.Equal(l.t, status, response.Code, response.Body.String())
	return response.Body.String()
}

func TestContextCacheLifecycle(t *testing.T) {
	lab := newContextCacheLab(t, 100)
	lab.google.answer = func(call contextCacheCall) (int, string) {
		switch {
		case call.provider == 91:
			return http.StatusTooManyRequests, `{"error":{"message":"busy"}}`
		case call.method == http.MethodDelete:
			return http.StatusOK, `{}`
		case strings.Contains(call.path, "cachedContents"):
			return http.StatusOK, `{"name":"cachedContents/secret-1","usageMetadata":{"totalTokenCount":10000}}`
		}
		return http.StatusOK, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10010,"cachedContentTokenCount":10000,"candidatesTokenCount":4}}`
	}

	created := lab.send(http.MethodPost, "/v1beta/cachedContents", contextCacheRequest, http.StatusOK)
	name := gjson.Get(created, "name").String()
	require.Regexp(t, `^cachedContents/[a-z0-9]+$`, name)
	require.NotContains(t, created, "secret-1")
	require.Equal(t, "models/gemini-3.8-flash", gjson.Get(created, "model").String())
	require.Equal(t, "book", gjson.Get(created, "displayName").String())
	require.EqualValues(t, 10000, gjson.Get(created, "usageMetadata.totalTokenCount").Int())
	require.WithinDuration(t, time.Now().Add(time.Hour), gjson.Get(created, "expireTime").Time(), 5*time.Second)
	require.Len(t, lab.google.calls, 2, "the relay is skipped and a busy provider is replaced")
	upstream := lab.google.calls[1]
	require.EqualValues(t, 92, upstream.provider)
	require.Equal(t, "3600s", gjson.Get(upstream.body, "ttl").String())
	require.True(t, strings.HasPrefix(gjson.Get(upstream.body, "displayName").String(), "tr-"))
	require.Equal(t, "long text", gjson.Get(upstream.body, "contents.0.parts.0.text").String())
	// 10,000 input tokens at $1/M plus one hour of storage at $1/M, at rate 2.
	require.InDelta(t, 0.02, lab.funds.LastCmd.BaseAmountUSD, 1e-9)
	require.InDelta(t, 0.04, lab.funds.LastCmd.BillableAmountUSD, 1e-9)
	require.Equal(t, 10000, lab.logs.LastLog.InputTokens)

	require.Equal(t, name, gjson.Get(lab.send(http.MethodGet, "/v1beta/"+name, "", http.StatusOK), "name").String())
	require.Equal(t, name, gjson.Get(lab.send(http.MethodGet, "/v1beta/cachedContents?pageSize=1", "", http.StatusOK), "cachedContents.0.name").String())

	lab.send(http.MethodPost, "/v1beta/models/gemini-3.8-flash:generateContent", `{"cachedContent":"`+name+`","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, http.StatusOK)
	require.Len(t, lab.google.calls, 3)
	require.EqualValues(t, 92, lab.google.calls[2].provider)
	require.Equal(t, "cachedContents/secret-1", gjson.Get(lab.google.calls[2].body, "cachedContent").String())

	// An extension charges the added hour alone.
	settled := lab.funds.Calls
	extended := lab.send(http.MethodPatch, "/v1beta/"+name+"?updateMask=ttl", `{"ttl":"7200s"}`, http.StatusOK)
	require.WithinDuration(t, time.Now().Add(2*time.Hour), gjson.Get(extended, "expireTime").Time(), 5*time.Second)
	require.Equal(t, settled+1, lab.funds.Calls)
	require.InDelta(t, 0.01, lab.funds.LastCmd.BaseAmountUSD, 1e-4)
	require.Zero(t, lab.logs.LastLog.InputTokens)
	lab.send(http.MethodPatch, "/v1beta/"+name, `{"ttl":"60s"}`, http.StatusOK)
	require.Equal(t, settled+1, lab.funds.Calls, "a shorter lifetime costs nothing")

	lab.send(http.MethodDelete, "/v1beta/"+name, "", http.StatusOK)
	lab.send(http.MethodGet, "/v1beta/"+name, "", http.StatusForbidden)
	require.Empty(t, lab.rows.entries)
}

func TestContextCacheReferenceIsolation(t *testing.T) {
	lab := newContextCacheLab(t, 100)
	lab.google.answer = func(contextCacheCall) (int, string) {
		return http.StatusOK, `{"name":"cachedContents/secret-1","usageMetadata":{"totalTokenCount":100}}`
	}
	name := gjson.Get(lab.send(http.MethodPost, "/v1beta/cachedContents", contextCacheRequest, http.StatusOK), "name").String()
	sent := len(lab.google.calls)
	generate := func(model, field, value string, status int) {
		lab.send(http.MethodPost, "/v1beta/models/"+model+":generateContent", `{"`+field+`":"`+value+`","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, status)
	}
	generate("gemini-3.8-flash", "cachedContent", "cachedContents/secret-1", http.StatusForbidden)
	generate("gemini-3.8-flash", `cachedContent`, "cachedContents/secret-1", http.StatusForbidden)
	generate("gemini-3.8-flash", "cached_content", name, http.StatusBadRequest)
	generate("gemini-3.1-pro", "cachedContent", name, http.StatusBadRequest)
	lab.key.ID++
	generate("gemini-3.8-flash", "cachedContent", name, http.StatusForbidden)
	lab.send(http.MethodDelete, "/v1beta/"+name, "", http.StatusForbidden)
	require.Len(t, lab.google.calls, sent)
}

func TestContextCacheUnaffordableIsUndone(t *testing.T) {
	lab := newContextCacheLab(t, 0.001)
	lab.google.answer = func(call contextCacheCall) (int, string) {
		if call.method == http.MethodDelete {
			return http.StatusOK, `{}`
		}
		return http.StatusOK, `{"name":"cachedContents/secret-1","usageMetadata":{"totalTokenCount":10000}}`
	}
	answer := lab.send(http.MethodPost, "/v1beta/cachedContents", contextCacheRequest, http.StatusForbidden)
	require.NotContains(t, answer, "No charges")
	require.Len(t, lab.google.calls, 2)
	require.Equal(t, http.MethodDelete, lab.google.calls[1].method)
	require.Equal(t, "/v1beta/cachedContents/secret-1", lab.google.calls[1].path)
	require.Empty(t, lab.rows.entries)
	require.InDelta(t, 0.01, lab.funds.LastCmd.BaseAmountUSD, 1e-9, "Google charged for the input")
}

func TestContextCacheUpstreamFailures(t *testing.T) {
	lab := newContextCacheLab(t, 100)
	status, answer := http.StatusBadRequest, `{"error":{"message":"content is too small"}}`
	lab.google.answer = func(contextCacheCall) (int, string) { return status, answer }
	require.Contains(t, lab.send(http.MethodPost, "/v1beta/cachedContents", contextCacheRequest, http.StatusBadRequest), "too small")
	require.Len(t, lab.google.calls, 1, "another provider would refuse the same content")
	require.Zero(t, lab.funds.Calls)
	lab.send(http.MethodPost, "/v1beta/cachedContents", strings.Replace(contextCacheRequest, "3600s", "90000s", 1), http.StatusBadRequest)
	lab.send(http.MethodPost, "/v1beta/cachedContents", strings.Replace(contextCacheRequest, "gemini-3.8-flash", "gemini-embedding-001", 1), http.StatusBadRequest)
	calls := len(lab.google.calls)
	foreign := strings.Replace(contextCacheRequest, `{"text":"long text"}`, `{"fileData":{"fileUri":"files/victim"}}`, 1)
	require.Contains(t, lab.send(http.MethodPost, "/v1beta/cachedContents", foreign, http.StatusBadRequest), "file URI is not available for this user")
	require.Len(t, lab.google.calls, calls)
	require.Len(t, lab.google.calls, 1)

	status, answer = http.StatusOK, `{"name":"cachedContents/secret-1","usageMetadata":{"totalTokenCount":10000}}`
	name := gjson.Get(lab.send(http.MethodPost, "/v1beta/cachedContents", contextCacheRequest, http.StatusOK), "name").String()
	settled := lab.funds.Calls
	status, answer = http.StatusBadRequest, `{"error":{"message":"bad ttl"}}`
	lab.send(http.MethodPatch, "/v1beta/"+name, `{"ttl":"7200s"}`, http.StatusBadRequest)
	// The outcome of a server error is unknown, so the change stays reserved.
	status = http.StatusInternalServerError
	lab.send(http.MethodPatch, "/v1beta/"+name, `{"ttl":"7200s"}`, http.StatusBadGateway)
	lab.send(http.MethodPatch, "/v1beta/"+name, `{"ttl":"7200s"}`, http.StatusConflict)
	require.Equal(t, settled, lab.funds.Calls)
}
