package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

const (
	arkModel    = "seedance-video"
	arkUpstream = "ep-20270101-abc"
	arkCreate   = `{"model":"seedance-video","content":[{"type":"text","text":"waves --dur 5"}],"ratio":"16:9"}`
)

// gateway_ark_tasks_scenario_test.go drives Ark video tasks through real routes,
// provider selection and settlement against a scripted Ark server.

// arkServer scripts one Ark account and keeps every received request.
type arkServer struct {
	*httptest.Server
	mu     sync.Mutex
	seen   []string // method, path and creation body
	status int      // reply status of the next requests
	reply  string   // reply body of the next requests
}

func newArkServer(t *testing.T, status int, reply string) *arkServer {
	s := &arkServer{status: status, reply: reply}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.seen = append(s.seen, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.status)
		_, _ = io.WriteString(w, s.reply)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *arkServer) script(status int, reply string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.reply = status, reply
}

func (s *arkServer) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := s.seen
	s.seen = nil
	return seen
}

// arkLab binds one OpenAI-compatible provider to every server, in priority order.
func arkLab(t *testing.T, prices map[string]*pricing.ModelPricing, servers ...*arkServer) (*protocolLabRouter, func(method, path, body string) *httptest.ResponseRecorder) {
	opts := labOptions{AllowedProtocols: []protocol.ProtocolID{protocol.ProtocolArkVideoTasks}, Pricing: prices}
	for i, server := range servers {
		opts.Providers = append(opts.Providers, labProvider{
			ID: int64(801 + i), Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey, BaseURL: server.URL,
			Model: arkModel, ModelMapping: map[string]string{arkModel: arkUpstream}, Priority: i,
			EnabledProtocols: []protocol.ProtocolID{protocol.ProtocolArkVideoTasks},
		})
	}
	lab := newProtocolLabRouter(t, opts)
	return lab, func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+lab.APIKey)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		lab.ServeHTTP(rec, req)
		return rec
	}
}

// TestArkVideoTaskLifecycle creates a task on the second provider after a rate
// limit, reads it until success and deletes it. Every later call stays on the
// owner, and only the first completed read is charged.
func TestArkVideoTaskLifecycle(t *testing.T) {
	limited := newArkServer(t, http.StatusTooManyRequests, `{"error":{"code":"RateLimitExceeded","message":"slow down"}}`)
	owner := newArkServer(t, http.StatusOK, `{"id":"cgt-2027-1"}`)
	lab, call := arkLab(t, nil, limited, owner)

	created := call(http.MethodPost, "/api/v3/contents/generations/tasks", arkCreate)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	require.JSONEq(t, `{"id":"cgt-2027-1"}`, created.Body.String())
	require.Len(t, limited.take(), 1)
	sent := owner.take()
	require.Len(t, sent, 1)
	body := strings.TrimPrefix(sent[0], "POST /api/v3/contents/generations/tasks ")
	require.Equal(t, arkUpstream, gjson.Get(body, "model").String())
	require.Equal(t, "16:9", gjson.Get(body, "ratio").String())
	require.Empty(t, lab.UsageLogs(), "creation is not charged")

	const task = "/api/v3/contents/generations/tasks/cgt-2027-1"
	owner.script(http.StatusOK, `{"id":"cgt-2027-1","model":"ep-20270101-abc","status":"running"}`)
	running := call(http.MethodGet, task, "")
	require.Equal(t, http.StatusOK, running.Code, running.Body.String())
	require.Empty(t, lab.UsageLogs())

	owner.script(http.StatusOK, `{"id":"cgt-2027-1","model":"ep-20270101-abc","status":"succeeded","content":{"video_url":"https://example.com/v.mp4"},"usage":{"completion_tokens":246840,"total_tokens":246840}}`)
	for _, path := range []string{task, "/v1/contents/generations/tasks/cgt-2027-1"} {
		done := call(http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, done.Code, done.Body.String())
		require.Equal(t, arkModel, gjson.Get(done.Body.String(), "model").String(), "the client sees its own model name")
		require.Equal(t, "https://example.com/v.mp4", gjson.Get(done.Body.String(), "content.video_url").String())
	}
	logs := lab.UsageLogs()
	require.Len(t, logs, 1, "a task is charged once")
	require.EqualValues(t, 802, logs[0].ProviderID)
	require.Equal(t, arkModel, logs[0].RequestedModel)
	require.Equal(t, 246840, logs[0].OutputTokens)
	require.Zero(t, logs[0].InputTokens)
	require.InDelta(t, 246840*2e-6, logs[0].ActualCost, 1e-9)

	owner.script(http.StatusOK, `{}`)
	require.Equal(t, http.StatusOK, call(http.MethodDelete, task, "").Code)
	require.Len(t, owner.take(), 4)
	require.Empty(t, limited.take(), "task access never selects another provider")
}

// TestArkVideoTaskRefusals checks requests that must not reach Ark, and paid
// writes with an unknown result that must not be repeated.
func TestArkVideoTaskRefusals(t *testing.T) {
	const path = "/api/v3/contents/generations/tasks"
	t.Run("before dispatch", func(t *testing.T) {
		server := newArkServer(t, http.StatusOK, `{"id":"cgt-1"}`)
		_, call := arkLab(t, nil, server)
		for _, tc := range []struct {
			method, path, body string
			status             int
		}{
			{http.MethodPost, path, `{"model":"seedance-video","content":[{"type":"text","text":"x"}],"callback_url":"https://example.com"}`, http.StatusBadRequest},
			{http.MethodPost, path, `{"model":"seedance-video","model":"other","content":[{"type":"text","text":"x"}]}`, http.StatusBadRequest},
			{http.MethodPost, path, `{"content":[]}`, http.StatusBadRequest},
			{http.MethodGet, path + "/cgt-of-someone-else", "", http.StatusNotFound},
			{http.MethodDelete, path + "/cgt-of-someone-else", "", http.StatusNotFound},
		} {
			rec := call(tc.method, tc.path, tc.body)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.NotEmpty(t, gjson.Get(rec.Body.String(), "error.message").String())
		}
		require.Empty(t, server.take())
	})
	t.Run("no output price", func(t *testing.T) {
		server := newArkServer(t, http.StatusOK, `{"id":"cgt-1"}`)
		_, call := arkLab(t, map[string]*pricing.ModelPricing{arkModel: {InputPricePerToken: 1e-6}, arkUpstream: {InputPricePerToken: 1e-6}}, server)
		rec := call(http.MethodPost, path, arkCreate)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Empty(t, server.take())
	})
	for name, reply := range map[string]struct {
		status int
		body   string
	}{
		"server error":    {http.StatusBadGateway, `{"error":{"message":"bad gateway"}}`},
		"missing task id": {http.StatusOK, `{"ok":true}`},
	} {
		t.Run(name, func(t *testing.T) {
			first := newArkServer(t, reply.status, reply.body)
			second := newArkServer(t, http.StatusOK, `{"id":"cgt-1"}`)
			_, call := arkLab(t, nil, first, second)
			rec := call(http.MethodPost, path, arkCreate)
			require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
			require.Len(t, first.take(), 1)
			require.Empty(t, second.take(), "a possibly accepted task is not submitted again")
		})
	}
	t.Run("ark rejects the request", func(t *testing.T) {
		first := newArkServer(t, http.StatusBadRequest, `{"error":{"code":"InvalidParameter","message":"ratio is invalid"}}`)
		second := newArkServer(t, http.StatusOK, `{"id":"cgt-1"}`)
		_, call := arkLab(t, nil, first, second)
		rec := call(http.MethodPost, path, arkCreate)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "InvalidParameter", gjson.Get(rec.Body.String(), "error.code").String())
		require.Empty(t, second.take())
	})
}
