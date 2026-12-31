package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/conversation"
	"github.com/TokenFlux/TokenRouter/internal/gateway/errorpolicy"
	"github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/health"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/modelinput"
	gatewayresponses "github.com/TokenFlux/TokenRouter/internal/gateway/provider/responses"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/selection"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/timing"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// request_filtered_test.go exercises the shared conversation loop and textSession
// with real RunHTTP against synthetic in-memory OpenAI pool providers. It covers
// cross-host failover, group and host isolation, sticky affinity preservation,
// output commitment, slot release, single billing, and bounded candidate selection.

const testFilteredEnvelope = `{"error":{"code":"request_rejected","type":"new_api_error","param":"","message":"请求被策略拒绝 (code: request_filtered) (request id: example123)"}}`

type filteredLoopAccount struct {
	target *gatewayprovider.ExecutionProvider
	bridge bool
}

type filteredProviderRepo struct {
	selection.Providers
	accounts []filteredLoopAccount
}

type filteredRuleRepo struct {
	errorpolicy.ErrorPassthroughRepository
}

type filteredSelectRecord struct {
	sessionHash string
	excluded    map[int64]struct{}
}

type filteredLoopHarness struct {
	groupID     int64
	accounts    []filteredLoopAccount
	hosts       []string
	maxSwitches int
	stickyID    int64

	stickyReads      int
	stickyWrites     []int64
	selects          []filteredSelectRecord
	urls             []string
	ids              []int64
	bodies           [][]byte
	redirectDisabled []bool

	selected map[int64]int
	released map[int64]int

	completeIDs []int64
	answers     []*http.Response
	answerHook  func(callIndex int, accountID int64, req *http.Request, resp *http.Response) (*http.Response, error)
}

type filteredLoopRunner struct {
	*textSession
	h *filteredLoopHarness
}

func (r *filteredProviderRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, _ string) ([]gatewayprovider.ExecutionProvider, error) {
	out := make([]gatewayprovider.ExecutionProvider, len(r.accounts))
	for i, a := range r.accounts {
		out[i] = *a.target
	}
	return out, nil
}

func (filteredRuleRepo) List(context.Context) ([]*errorpolicy.ErrorPassthroughRule, error) {
	return []*errorpolicy.ErrorPassthroughRule{{
		Name: "filtered-map", Enabled: true, Priority: 1, Platforms: []string{"openai"},
		MatchMode: "any", ErrorCodes: []int{400}, ResponseCode: new(422), CustomMessage: new("mapped"),
	}}, nil
}

func (r *filteredLoopRunner) Complete() {
	if r.provider != nil {
		r.h.completeIDs = append(r.h.completeIDs, r.provider.Record.ID)
	}
}

func filteredTarget(id int64, groupID int64, host string) *gatewayprovider.ExecutionProvider {
	return gatewayprovider.NewExecutionProvider(&providercore.Record{
		ID: id, Name: host, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey,
		Status: providercore.StatusActive, Schedulable: true, GroupIDs: []int64{groupID},
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://" + host, "pool_mode": true},
	})
}

func defaultFilteredAccounts(groupID int64) []filteredLoopAccount {
	hosts := []string{"a.example", "A.example:8443", "untrusted.example", "b.example", "c.example"}
	out := make([]filteredLoopAccount, len(hosts))
	for i, host := range hosts {
		out[i] = filteredLoopAccount{target: filteredTarget(int64(i+1), groupID, host)}
	}
	return out
}

func jsonUpstream(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func filteredSuccessResponse() *http.Response {
	return jsonUpstream(200, `{"id":"resp_example","model":"gpt-5.1","object":"response","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
}

func (h *filteredLoopHarness) run(t *testing.T, body string, mutate func(*textSession, *gin.Context)) (*textSession, int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader([]byte(body)))
	c.Request.Header.Set("Content-Type", "application/json")

	group := &routing.Group{ID: h.groupID}
	key := &apikey.APIKey{ID: 99, GroupID: &h.groupID, Group: group}
	repo := &filteredProviderRepo{accounts: h.accounts}
	compatible := selection.NewCompatible(selection.CompatibleDependencies{Reads: selection.Reads{Providers: repo}}, selection.Options{})
	byID := make(map[int64]filteredLoopAccount, len(h.accounts))
	for _, a := range h.accounts {
		byID[a.target.Record.ID] = a
	}
	h.selected = map[int64]int{}
	h.released = map[int64]int{}
	h.completeIDs = nil
	h.selects = nil

	selectFn := func(_ context.Context, in selection.TextRequest) (*gatewayprovider.SelectionResult, scheduler.PlatformDecision, error) {
		ex := make(map[int64]struct{}, len(in.Excluded))
		for id := range in.Excluded {
			ex[id] = struct{}{}
		}
		h.selects = append(h.selects, filteredSelectRecord{sessionHash: in.SessionHash, excluded: ex})
		if in.SessionHash != "" {
			h.stickyReads++
		}
		for _, candidate := range h.accounts {
			id := candidate.target.Record.ID
			if _, skip := in.Excluded[id]; skip {
				continue
			}
			if in.RetryProviderID != 0 && id != in.RetryProviderID {
				continue
			}
			h.selected[id]++
			return &gatewayprovider.SelectionResult{
				Provider: candidate.target, Acquired: true,
				ReleaseFunc: func() { h.released[id]++ },
			}, scheduler.PlatformDecision{}, nil
		}
		return nil, scheduler.PlatformDecision{}, scheduler.ErrNoAvailableProviders
	}

	s := &textSession{
		source: protocol.ProtocolOpenAIResponses, c: c, apiKey: key, reqLog: zap.NewNop(),
		body: []byte(body), forwardBody: []byte(body), sessionHashBody: []byte(body),
		reqModel: "gpt-5.1", forwardModel: "gpt-5.1",
		reqStream:     gjson.Get(body, "stream").Bool(),
		streamStarted: new(bool), repairs: new(upstream.RepairBudget),
		filteredHosts: h.hosts,
		bindings: AttemptBindings{
			Support: &gatewayhttp.AttemptResources{},
			Selection: SelectionPorts{
				SelectText:                        selectFn,
				PrepareOpenAIRequestFilteredRetry: compatible.PrepareOpenAIRequestFilteredRetry,
			},
		},
	}
	if h.stickyID > 0 {
		s.sessionHash = "sticky-hash"
		s.bindings.Sessions.StickyProviderID = func(context.Context, *int64, string) int64 {
			h.stickyReads++
			return h.stickyID
		}
		s.bindings.Sessions.ReplaceSticky = func(_ context.Context, _ *int64, _ string, change scheduler.StickyReplacement) error {
			h.stickyWrites = append(h.stickyWrites, change.To)
			return nil
		}
	}
	s.bindings.Forward.Exchange = h.exchangeFn(t, byID)

	if mutate != nil {
		mutate(s, c)
	}
	runner := &filteredLoopRunner{textSession: s, h: h}
	_, _ = conversation.Run(conversation.Options{MaxSwitches: h.maxSwitches}, runner)
	require.Equal(t, h.selected, h.released, "every selected Acquired slot must be released exactly once")
	return s, rec.Code, rec.Body.String()
}

func (h *filteredLoopHarness) exchangeFn(t *testing.T, byID map[int64]filteredLoopAccount) func(context.Context, *gin.Context, *gatewayprovider.ExecutionProvider, gatewayexchange.TextExchange) (*execution.Observation, error) {
	t.Helper()
	return func(ctx context.Context, c *gin.Context, p *gatewayprovider.ExecutionProvider, in gatewayexchange.TextExchange) (*execution.Observation, error) {
		acct := byID[p.Record.ID]
		attemptBody := in.Body
		if acct.bridge {
			next, err := sjson.SetBytes(attemptBody, "tools", []map[string]string{{"type": "image_generation"}})
			require.NoError(t, err)
			attemptBody = next
		}
		imageIntent := modelinput.ImageIntent().IsImageGenerationIntent("/v1/responses", "gpt-5.1", attemptBody)

		rfCtx, rfEnabled := failover.OpenAIRequestFilteredFromContext(ctx)
		var rfOpts *gatewayresponses.RequestFilteredOptions
		host := ""
		if rfEnabled && len(rfCtx.Hosts) > 0 {
			host = gatewayprovider.OpenAIRequestFilteredHost(p, rfCtx.Hosts)
			if host != "" {
				rfOpts = &gatewayresponses.RequestFilteredOptions{
					Host: host, Alternate: rfCtx.Alternate, ImageIntent: imageIntent, MaxErrorBodyBytes: 512 << 10,
					ReplaySafe: func(current []byte) bool {
						return gatewayhttp.OpenAIRequestFilteredReplaySafe(c, current, imageIntent)
					},
					PassthroughRuleMatched: func(payload []byte) bool {
						rules := gatewayhttp.BoundErrorPassthroughService(c)
						return rules != nil && rules.MatchRule(capability.PlatformOpenAI, http.StatusBadRequest, payload) != nil
					},
				}
			}
		}
		if rfCtx.Alternate && (host == "" || host == rfCtx.SourceHost) {
			return nil, failover.NewOpenAIRequestFilteredFailure(failover.NextProviderStop)
		}

		buildRequest := func(reqCtx context.Context, body []byte) (*http.Request, error) {
			target := strings.TrimRight(gatewayprovider.ExecutionProtocolTarget(p).BaseURL(), "/") + "/v1/responses"
			req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, target, strings.NewReader(string(body)))
			if err != nil {
				return nil, err
			}
			if rfOpts != nil {
				reqHost := strings.ToLower(strings.TrimSuffix(req.URL.Hostname(), "."))
				wrongDest := req.URL.Scheme != "https" || !strings.EqualFold(reqHost, rfOpts.Host)
				if wrongDest || rfOpts.Alternate && !rfOpts.ReplaySafe(body) {
					_ = req.Body.Close()
					return nil, failover.NewOpenAIRequestFilteredFailure(failover.NextProviderStop)
				}
				req = req.WithContext(upstream.WithHTTPUpstreamRedirectsDisabled(req.Context()))
			}
			return req, nil
		}

		doCall := func(req *http.Request) (*http.Response, error) {
			callIdx := len(h.urls)
			payload, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			h.urls = append(h.urls, req.URL.String())
			h.ids = append(h.ids, p.Record.ID)
			h.bodies = append(h.bodies, payload)
			h.redirectDisabled = append(h.redirectDisabled, upstream.HTTPUpstreamRedirectsDisabled(req.Context()))
			var resp *http.Response
			if len(h.answers) > 0 {
				resp = h.answers[0]
				h.answers = h.answers[1:]
			} else {
				resp = jsonUpstream(http.StatusInternalServerError, `{"error":{"message":"unscripted"}}`)
			}
			if h.answerHook != nil {
				return h.answerHook(callIdx, p.Record.ID, req, resp)
			}
			return resp, nil
		}

		// Deliver scripted 2xx answers directly so RunHTTP error and recovery
		// handling stays the focus without a full response-reader fixture stack.
		if len(h.answers) > 0 && h.answers[0].StatusCode >= 200 && h.answers[0].StatusCode < 300 {
			req, err := buildRequest(ctx, attemptBody)
			if err != nil {
				return nil, err
			}
			resp, err := doCall(req)
			require.NoError(t, err)
			payload, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			_ = resp.Body.Close()
			contentType := resp.Header.Get("Content-Type")
			if contentType == "" {
				contentType = "application/json"
			}
			c.Data(resp.StatusCode, contentType, payload)
			gatewayhttp.MarkResponseCommitted(c)
			return &execution.Observation{
				Timings: &timing.Performance{}, Usage: wire.ForwardUsage{},
				ModelIdentity: execution.ModelIdentity{Model: "gpt-5.1", BillingModel: "gpt-5.1", UpstreamModel: "gpt-5.1"},
				Stream:        in.Stream,
			}, nil
		}

		options := gatewayresponses.HTTPOptions{
			Exchange: openai.HTTPExchangeOptions{
				RequestContext: func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} },
				Build:          buildRequest,
				ApplyHeaders:   func(http.Header) {},
				Latency:        func(time.Duration) {},
				TransportError: func(err error) error { return err },
				Do:             doCall,
			},
			ReadErrorBody:          func(resp *http.Response) []byte { b, _ := io.ReadAll(resp.Body); return b },
			ReadErrorBodyWithError: func(resp *http.Response) ([]byte, error) { return io.ReadAll(resp.Body) },
			ShouldFailover:         health.ShouldFailoverOpenAIResponse,
			HTTPFailover: func(resp *http.Response, payload []byte, _ string, _ string) error {
				return &failover.UpstreamFailoverError{
					StatusCode: resp.StatusCode, Platform: capability.PlatformOpenAI,
					ResponseBody: payload, ResponseHeaders: resp.Header.Clone(),
					RetryableOnSameProvider: true, NextProviderAction: failover.NextProviderRetry,
				}
			},
			ErrorResponse: func(resp *http.Response, _ []byte, _ string) error {
				payload, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				msg := strings.TrimSpace(gjson.GetBytes(payload, "error.message").String())
				code := gjson.GetBytes(payload, "error.code").String()
				if msg == "" {
					msg = "Upstream request failed"
				}
				status, kind, message, _ := gatewayhttp.ApplyErrorPassthroughRule(c, capability.PlatformOpenAI, resp.StatusCode, payload, resp.StatusCode, "invalid_request_error", msg)
				gatewayhttp.SetOpsUpstreamError(c, resp.StatusCode, msg, "")
				gatewayhttp.MarkResponseCommitted(c)
				gatewayhttp.DefaultOpenAIErrorOutput().WriteStreamingErrorWithCode(c, status, kind, code, message, c.Writer.Written(), false)
				return errors.New("upstream error")
			},
			RequestFiltered: rfOpts,
		}
		result, err := gatewayresponses.RunHTTP(ctx, gatewayresponses.HTTPInput{
			Body: attemptBody, LineageEntryBody: attemptBody, ProviderID: p.Record.ID,
			ProviderName: p.Record.Name, Platform: p.Record.Platform, OriginalModel: "gpt-5.1",
			BillingModel: "gpt-5.1", UpstreamModel: "gpt-5.1", Stream: in.Stream, StartedAt: time.Now(),
		}, options)
		return result, err
	}
}

func TestTextSessionFilteredResponsesMatrix(t *testing.T) {
	const normal = `{"model":"gpt-5.1","input":"hello","prompt_cache_key":"shared"}`
	for _, tc := range []struct {
		name       string
		wantIDs    []int64
		wantStatus int
	}{
		{"default off", []int64{1}, 400},
		{"different host", []int64{1, 4}, 200},
		{"different inner code", []int64{1}, 400},
		{"suffix", []int64{1}, 400},
		{"read error", []int64{1}, 400},
		{"source bridge", []int64{1}, 400},
		{"alternate bridge", []int64{1}, 400},
		{"stream", []int64{1, 4}, 200},
		{"structured", []int64{1, 4}, 200},
		{"repeat rejection", []int64{1, 4}, 400},
		{"budget exhausted", []int64{1}, 400},
		{"no alternate", []int64{1}, 400},
		{"passthrough account", []int64{1}, 400},
		{"non-pool alternate", []int64{1, 5}, 200},
		{"ineligible alternates", []int64{1}, 400},
		{"forced non-openai platform", []int64{1}, 400},
		{"untrusted source", []int64{1}, 400},
		{"private state", []int64{1}, 400},
		{"turn state", []int64{1}, 400},
		{"passthrough rule", []int64{1}, 422},
		{"cyber policy", []int64{1}, 400},
		{"committed", []int64{1}, 200},
		{"alternate failure", []int64{1, 4}, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &filteredLoopHarness{
				groupID: 3132, hosts: []string{"a.example", "b.example", "c.example"},
				maxSwitches: 3, accounts: defaultFilteredAccounts(3132),
			}
			h.answers = []*http.Response{jsonUpstream(400, testFilteredEnvelope), filteredSuccessResponse()}
			body := normal
			switch tc.name {
			case "default off":
				h.hosts = nil
			case "different inner code":
				h.answers[0] = jsonUpstream(400, strings.Replace(testFilteredEnvelope, "request_filtered", "content_filter", 1))
			case "suffix":
				h.answers[0] = jsonUpstream(400, strings.Replace(testFilteredEnvelope, "example123)", "example123) extra", 1))
			case "read error":
				resp := h.answers[0]
				resp.Body = io.NopCloser(io.MultiReader(resp.Body, iotest.ErrReader(io.ErrUnexpectedEOF)))
			case "source bridge":
				h.accounts[0].bridge = true
			case "alternate bridge":
				h.accounts[3].bridge = true
			case "stream":
				body = `{"model":"gpt-5.1","input":"hello","stream":true}`
				h.answers[1] = jsonUpstream(200, `{"id":"resp_example","status":"completed"}`)
			case "structured":
				h.answers[0] = jsonUpstream(400, `{"error":{"code":"request_filtered"}}`)
			case "repeat rejection":
				h.answers[1] = jsonUpstream(400, testFilteredEnvelope)
			case "alternate failure":
				h.answers[1] = jsonUpstream(502, `{"error":{"message":"failure"}}`)
			case "no alternate":
				h.accounts = h.accounts[:3]
			case "passthrough account":
				h.accounts[0].target.Record.Extra = map[string]any{"openai_passthrough": true}
			case "non-pool alternate":
				delete(h.accounts[3].target.Record.Credentials, "pool_mode")
			case "ineligible alternates":
				h.accounts[3].target.Record.Extra = map[string]any{"openai_passthrough": true}
				h.accounts[4].target.Record.Extra = map[string]any{"openai_text_route_mode": "force_chat_completions"}
			case "private state":
				body = `{"model":"gpt-5.1","input":"hello","store":true}`
			case "cyber policy":
				h.answers[0] = jsonUpstream(400, `{"error":{"code":"cyber_policy","message":"Request filtered"}}`)
			case "untrusted source":
				h.hosts = []string{"b.example", "c.example"}
			case "budget exhausted":
				h.maxSwitches = 0
			}

			sticky := tc.name == "different host" || tc.name == "repeat rejection" || tc.name == "non-pool alternate"
			if sticky {
				h.stickyID = 1
			}
			_, status, responseBody := h.run(t, body, func(s *textSession, c *gin.Context) {
				switch tc.name {
				case "forced non-openai platform":
					s.requestPlatform = capability.PlatformAnthropic
				case "passthrough rule":
					svc := errorpolicy.NewErrorPassthroughService(filteredRuleRepo{}, nil)
					require.NoError(t, svc.StartContext(t.Context()))
					t.Cleanup(svc.Stop)
					gatewayhttp.BindErrorPassthroughService(c, svc)
				case "turn state":
					c.Request.Header.Set("X-Codex-Turn-State", "opaque")
				case "committed":
					gatewayhttp.MarkResponseCommitted(c)
					c.String(http.StatusOK, "done")
				}
			})

			require.Equal(t, tc.wantIDs, h.ids, responseBody)
			require.Equal(t, tc.wantStatus, status, responseBody)
			for _, disabled := range h.redirectDisabled {
				if tc.name == "default off" || tc.name == "untrusted source" || tc.name == "passthrough account" {
					require.False(t, disabled)
				} else {
					require.True(t, disabled)
				}
			}
			if len(h.ids) == 2 {
				wantURL := "https://b.example/v1/responses"
				if tc.name == "non-pool alternate" {
					wantURL = "https://c.example/v1/responses"
				}
				require.Equal(t, []string{"https://a.example/v1/responses", wantURL}, h.urls)
				for _, sent := range h.bodies {
					require.Equal(t, "gpt-5.1", gjson.GetBytes(sent, "model").String())
				}
			}
			switch tc.name {
			case "repeat rejection", "budget exhausted", "no alternate", "ineligible alternates", "private state", "turn state":
				require.Equal(t, "request_filtered", gjson.GetBytes([]byte(responseBody), "error.code").String())
			case "source bridge":
				require.Contains(t, string(h.bodies[0]), "image_generation")
				require.Equal(t, "request_filtered", gjson.GetBytes([]byte(responseBody), "error.code").String())
			case "alternate bridge":
				require.NotContains(t, responseBody, "image_generation")
				require.Equal(t, "request_filtered", gjson.GetBytes([]byte(responseBody), "error.code").String())
			}
			if tc.name == "committed" {
				require.Equal(t, "done", responseBody)
				require.Empty(t, h.completeIDs)
				return
			}
			if tc.wantStatus == http.StatusOK {
				require.Contains(t, responseBody, "resp_example")
				require.NotContains(t, responseBody, "request_filtered")
				require.Equal(t, []int64{h.ids[len(h.ids)-1]}, h.completeIDs, "billing captured exactly once for serving provider")
			} else {
				require.Empty(t, h.completeIDs, "failed requests never submit billing completion")
			}
			if sticky {
				require.Len(t, h.selects, 2)
				require.NotEmpty(t, h.selects[0].sessionHash)
				require.Empty(t, h.selects[1].sessionHash, "alternate selection never reads sticky session hash")
				require.Empty(t, h.stickyWrites, "alternate selection never rewrites sticky binding")
				require.Equal(t, 2, h.stickyReads, "only Begin and first selection read sticky binding")
			}
		})
	}
}

func TestTextSessionFilteredSelectionBoundAndPostSelectionVetoes(t *testing.T) {
	t.Run("non-pool members pre-excluded within one scheduler pass", func(t *testing.T) {
		accounts := make([]filteredLoopAccount, 101)
		accounts[0] = filteredLoopAccount{target: filteredTarget(1, 3132, "a.example")}
		for i := 1; i < 101; i++ {
			target := filteredTarget(int64(i+1), 3132, "b.example")
			delete(target.Record.Credentials, "pool_mode")
			accounts[i] = filteredLoopAccount{target: target}
		}
		h := &filteredLoopHarness{
			groupID: 3132, hosts: []string{"a.example", "b.example"}, maxSwitches: 3,
			accounts: accounts, answers: []*http.Response{jsonUpstream(400, testFilteredEnvelope)},
		}
		_, status, body := h.run(t, `{"model":"gpt-5.1","input":"hello"}`, nil)
		require.Equal(t, []int64{1}, h.ids)
		require.Equal(t, http.StatusBadRequest, status)
		require.Equal(t, "request_filtered", gjson.GetBytes([]byte(body), "error.code").String())
		require.LessOrEqual(t, len(h.selects), 2)
	})

	for _, tc := range []struct {
		name        string
		revoke      func(*providercore.Record)
		wantHTTPIDs []int64
		wantStatus  int
		revokePeer  bool
	}{
		{
			name:        "pool_mode revoked then clean peer serves",
			revoke:      func(r *providercore.Record) { delete(r.Credentials, "pool_mode") },
			wantHTTPIDs: []int64{1, 5},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "host collapsed to source after selection",
			revoke:      func(r *providercore.Record) { r.Credentials["base_url"] = "https://a.example/v1" },
			wantHTTPIDs: []int64{1, 5},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "all alternates untrusted after selection",
			revoke:      func(r *providercore.Record) { r.Credentials["base_url"] = "https://untrusted.example" },
			wantHTTPIDs: []int64{1},
			wantStatus:  http.StatusBadRequest,
			revokePeer:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts := []filteredLoopAccount{
				{target: filteredTarget(1, 3132, "a.example")},
				{target: filteredTarget(4, 3132, "b.example")},
				{target: filteredTarget(5, 3132, "c.example")},
			}
			h := &filteredLoopHarness{
				groupID: 3132, hosts: []string{"a.example", "b.example", "c.example"}, maxSwitches: 3,
				accounts: accounts, answers: []*http.Response{jsonUpstream(400, testFilteredEnvelope), filteredSuccessResponse()},
			}
			s, status, _ := h.run(t, `{"model":"gpt-5.1","input":"hello"}`, func(s *textSession, _ *gin.Context) {
				inner := s.bindings.Selection.SelectText
				s.bindings.Selection.SelectText = func(ctx context.Context, in selection.TextRequest) (*gatewayprovider.SelectionResult, scheduler.PlatformDecision, error) {
					res, dec, err := inner(ctx, in)
					if err == nil && s.filteredSource != "" && res.Provider != nil {
						record := providercore.CloneRecord(&res.Provider.Record)
						if res.Provider.Record.ID == 4 || (tc.revokePeer && res.Provider.Record.ID != 1) {
							tc.revoke(record)
						}
						cloned := *res
						clonedProvider := *res.Provider
						clonedProvider.Record = *record
						cloned.Provider = &clonedProvider
						return &cloned, dec, nil
					}
					return res, dec, err
				}
			})
			require.Equal(t, tc.wantHTTPIDs, h.ids)
			require.Equal(t, tc.wantStatus, status)
			require.Equal(t, 1, s.switchCount, "post-selection skips never spend extra switch budget")
			require.Equal(t, h.selected, h.released, "revoked candidates release their acquired capacity once")
			if tc.wantStatus == http.StatusOK {
				require.Equal(t, []int64{5}, h.completeIDs)
			} else {
				require.Empty(t, h.completeIDs)
			}
		})
	}
}
