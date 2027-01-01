package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	gatewayws "github.com/TokenFlux/TokenRouter/internal/gateway/ws"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// traffic_hook_test.go checks where extension hooks act on HTTP replies and
// WebSocket frames. A controlled chain stands for the extension host; request
// pipelines and real plugins are covered by the application scenarios.

// errHookDown is the failure of a required extension.
var errHookDown = errors.New("extension down")

// hookChain is a controlled extension chain that is also its own registry.
type hookChain struct {
	mu       sync.Mutex                   // protects the observations
	inactive bool                         // registry without any extension
	calls    []traffichook.Call           // opened requests
	requests []string                     // bodies seen by request hooks
	replies  []string                     // bodies seen by reply hooks
	events   []string                     // payloads seen by event hooks
	closed   int                          // released chains
	request  func([]byte) ([]byte, error) // request hook, nil when absent
	reply    func([]byte) ([]byte, error) // reply hook, nil when absent
	event    func([]byte) ([]byte, error) // event hook, nil when absent
}

// benchmarkChain keeps every content without recording it.
type benchmarkChain struct{}

// Active and Open make the chain a registry for every group except 99.
func (h *hookChain) Active() bool { return !h.inactive }

func (h *hookChain) Open(call traffichook.Call) traffichook.Chain {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, call)
	if call.GroupID == 99 {
		return nil
	}
	return h
}

// HandlesRequests, HandlesResponses, and HandlesEvents follow the configured functions.
func (h *hookChain) HandlesRequests() bool  { return h.request != nil }
func (h *hookChain) HandlesResponses() bool { return h.reply != nil }
func (h *hookChain) HandlesEvents() bool    { return h.event != nil }

func (h *hookChain) run(seen *[]string, hook func([]byte) ([]byte, error), body []byte, check traffichook.Check) ([]byte, error) {
	h.mu.Lock()
	*seen = append(*seen, string(body))
	h.mu.Unlock()
	result, err := hook(body)
	if err != nil {
		return nil, err
	}
	return check(body, result)
}

// Request, Response, and Event run one configured function with the gateway's check.
func (h *hookChain) Request(_ context.Context, body []byte, check traffichook.Check) ([]byte, error) {
	return h.run(&h.requests, h.request, body, check)
}

func (h *hookChain) Response(_ context.Context, body []byte, check traffichook.Check) ([]byte, error) {
	return h.run(&h.replies, h.reply, body, check)
}

func (h *hookChain) Event(_ context.Context, _ string, body []byte, check traffichook.Check) ([]byte, error) {
	return h.run(&h.events, h.event, body, check)
}

// Close counts released chains.
func (h *hookChain) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed++
}

// swapHook replaces one text in every content.
func swapHook(from, to string) func([]byte) ([]byte, error) {
	return func(body []byte) ([]byte, error) { return bytes.ReplaceAll(body, []byte(from), []byte(to)), nil }
}

// failHook returns the same error for every content.
func failHook(err error) func([]byte) ([]byte, error) {
	return func([]byte) ([]byte, error) { return nil, err }
}

// hookedKey belongs to group 7.
func hookedKey() *apikey.APIKey {
	group := int64(7)
	return &apikey.APIKey{ID: 1, GroupID: &group}
}

// serveHooked runs one request through the middleware. The handler receives the hooked body.
func serveHooked(registry traffichook.Registry, in HookedRequest, handler func(*gin.Context, []byte)) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) { c.String(http.StatusInternalServerError, "recovered") }), TrafficHooks(registry))
	engine.POST("/", func(c *gin.Context) {
		if in.Key == nil {
			in.Key = hookedKey()
		}
		if in.Operation == "" {
			in.Operation = traffichook.OperationGenerate
		}
		if in.Body == nil {
			in.Body = []byte(`{"model":"m","stream":true,"input":"secret"}`)
		}
		if body, ok := HookRequest(c, in); ok {
			handler(c, body)
		}
	})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
	return recorder
}

// streamReply writes the given chunks as one event stream and returns the first write error.
func streamReply(c *gin.Context, chunks ...string) error {
	c.Header("Content-Type", "text/event-stream")
	c.Status(http.StatusOK)
	for _, chunk := range chunks {
		if _, err := c.Writer.WriteString(chunk); err != nil {
			return err
		}
		c.Writer.Flush()
	}
	return nil
}

// TestHookRequestStaysOutOfUnusedRequests keeps the original writer and body
// without an extension, without a group, and for another group.
func TestHookRequestStaysOutOfUnusedRequests(t *testing.T) {
	body := []byte(`{"model":"m"}`)
	other := int64(99)
	for name, test := range map[string]struct {
		registry traffichook.Registry
		key      *apikey.APIKey
	}{
		"no registry": {nil, hookedKey()},
		"inactive":    {&hookChain{inactive: true, request: failHook(errHookDown)}, hookedKey()},
		"no group":    {&hookChain{request: failHook(errHookDown)}, &apikey.APIKey{ID: 1}},
		"other group": {&hookChain{request: failHook(errHookDown)}, &apikey.APIKey{ID: 1, GroupID: &other}},
	} {
		recorder := serveHooked(test.registry, HookedRequest{Key: test.key, Body: body}, func(c *gin.Context, got []byte) {
			require.Same(t, &body[0], &got[0], name)
			c.JSON(http.StatusOK, gin.H{"id": "a"})
		})
		require.JSONEq(t, `{"id":"a"}`, recorder.Body.String(), name)
	}
}

// TestHookRequestChangesBody hands the changed body to the entry and describes the call.
func TestHookRequestChangesBody(t *testing.T) {
	chain := &hookChain{request: swapHook("secret", "[gone]")}
	serveHooked(chain, HookedRequest{Protocol: protocol.ProtocolOpenAIResponses, UserID: 5}, func(c *gin.Context, body []byte) {
		require.JSONEq(t, `{"model":"m","stream":true,"input":"[gone]"}`, string(body))
		c.Status(http.StatusNoContent)
	})
	require.Equal(t, []traffichook.Call{{Protocol: protocol.ProtocolOpenAIResponses, Operation: traffichook.OperationGenerate, Model: "m", Stream: true, GroupID: 7, UserID: 5}}, chain.calls)
	require.Equal(t, 1, chain.closed)
	serveHooked(chain, HookedRequest{Body: []byte(`{"broken"`)}, func(_ *gin.Context, body []byte) {
		require.Equal(t, `{"broken"`, string(body), "the entry rejects malformed input itself")
	})
	require.Len(t, chain.requests, 1)
}

// TestHookRequestErrorsFollowProtocol reports refusals and failures in the client's format.
func TestHookRequestErrorsFollowProtocol(t *testing.T) {
	refusal := &traffichook.Rejection{Status: http.StatusUnavailableForLegalReasons, Message: "not allowed here"}
	for _, test := range []struct {
		protocol protocol.ProtocolID
		err      error
		status   int
		fields   map[string]string
	}{
		{protocol.ProtocolOpenAIResponses, refusal, 451, map[string]string{"error.code": "request_rejected_by_extension", "error.message": "not allowed here"}},
		{protocol.ProtocolAnthropicMessages, refusal, 451, map[string]string{"type": "error", "error.message": "not allowed here"}},
		{protocol.ProtocolGeminiGenerateContent, refusal, 451, map[string]string{"error.code": "451", "error.message": "not allowed here"}},
		{protocol.ProtocolOpenAIChatCompletions, errHookDown, 503, map[string]string{"error.type": "api_error", "error.code": "gateway_extension_unavailable"}},
	} {
		recorder := serveHooked(&hookChain{request: failHook(test.err)}, HookedRequest{Protocol: test.protocol}, func(*gin.Context, []byte) {
			t.Fatal("a refused request must not continue")
		})
		require.Equal(t, test.status, recorder.Code)
		for path, want := range test.fields {
			require.Equal(t, want, gjson.Get(recorder.Body.String(), path).String(), "%s %s", test.protocol, path)
		}
		require.NotContains(t, recorder.Body.String(), errHookDown.Error(), "internal causes stay in the log")
	}
}

// TestHookedReply delivers the changed reply once the handler is done.
func TestHookedReply(t *testing.T) {
	chain := &hookChain{reply: swapHook("secret", "[gone, and longer]")}
	recorder := serveHooked(chain, HookedRequest{}, func(c *gin.Context, _ []byte) {
		c.Header("Content-Length", "15")
		c.Data(http.StatusOK, "application/json", []byte(`{"id":"secret"}`))
		require.True(t, c.Writer.Written(), "a provider retry must not follow an accepted reply")
		require.Equal(t, 15, c.Writer.Size())
	})
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Empty(t, recorder.Header().Get("Content-Length"))
	require.JSONEq(t, `{"id":"[gone, and longer]"}`, recorder.Body.String())
	require.Equal(t, 1, chain.closed)
}

// TestHookedReplyExclusions leaves errors, other media, and counts unread.
func TestHookedReplyExclusions(t *testing.T) {
	chain := &hookChain{reply: failHook(errHookDown), event: failHook(errHookDown)}
	recorder := serveHooked(chain, HookedRequest{}, func(c *gin.Context, _ []byte) { c.JSON(http.StatusTooManyRequests, gin.H{"error": "slow"}) })
	require.Equal(t, http.StatusTooManyRequests, recorder.Code)
	recorder = serveHooked(chain, HookedRequest{}, func(c *gin.Context, _ []byte) { c.Data(http.StatusOK, "image/png", []byte("png")) })
	require.Equal(t, "png", recorder.Body.String())
	recorder = serveHooked(chain, HookedRequest{Operation: traffichook.OperationCountTokens}, func(c *gin.Context, _ []byte) { c.JSON(http.StatusOK, gin.H{"input_tokens": 3}) })
	require.JSONEq(t, `{"input_tokens":3}`, recorder.Body.String())
	require.Empty(t, chain.replies)
}

// TestHookedReplyFailure replaces the whole reply by one error.
func TestHookedReplyFailure(t *testing.T) {
	for err, status := range map[error]int{errHookDown: 503, &traffichook.Rejection{Status: 403, Message: "no"}: 403} {
		recorder := serveHooked(&hookChain{reply: failHook(err)}, HookedRequest{}, func(c *gin.Context, _ []byte) { c.JSON(http.StatusOK, gin.H{"id": "secret"}) })
		require.Equal(t, status, recorder.Code)
		require.NotContains(t, recorder.Body.String(), "secret")
		require.True(t, gjson.Get(recorder.Body.String(), "error.message").Exists())
	}
}

// TestHookedReplyHeartbeats sends leading whitespace at once and reports a late
// failure inside the response that it committed.
func TestHookedReplyHeartbeats(t *testing.T) {
	chain := &hookChain{reply: failHook(errHookDown)}
	recorder := serveHooked(chain, HookedRequest{}, func(c *gin.Context, _ []byte) {
		c.Header("Content-Type", "application/json")
		_, err := c.Writer.WriteString(" \n")
		require.NoError(t, err)
		c.Writer.Flush()
		require.Equal(t, 2, c.Writer.Size())
		_, err = c.Writer.WriteString(`{"id":"secret"}`)
		require.NoError(t, err)
	})
	require.Equal(t, http.StatusOK, recorder.Code)
	require.True(t, recorder.Flushed)
	require.True(t, strings.HasPrefix(recorder.Body.String(), " \n{"))
	require.Equal(t, "gateway_extension_unavailable", gjson.Get(recorder.Body.String(), "error.code").String())
	require.NotContains(t, recorder.Body.String(), "secret")
}

// TestHookedReplyPanic drops a collected reply so that recovery can answer.
func TestHookedReplyPanic(t *testing.T) {
	chain := &hookChain{reply: swapHook("a", "b")}
	recorder := serveHooked(chain, HookedRequest{}, func(c *gin.Context, _ []byte) {
		c.JSON(http.StatusOK, gin.H{"id": "secret"})
		panic("handler failed")
	})
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.Equal(t, "recovered", recorder.Body.String())
	require.Equal(t, 1, chain.closed)
}

// TestHookedReplyBound hands an oversized reply to the chain before the handler ends.
func TestHookedReplyBound(t *testing.T) {
	chain := &hookChain{reply: failHook(errHookDown)}
	recorder := serveHooked(chain, HookedRequest{}, func(c *gin.Context, _ []byte) {
		c.Header("Content-Type", "application/json")
		_, err := c.Writer.Write(append([]byte(`{"id":"`), make([]byte, traffichook.MaxBody)...))
		require.Error(t, err)
		_, err = c.Writer.WriteString(`"}`)
		require.Error(t, err)
	})
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Less(t, recorder.Body.Len(), 1000)
}

// TestHookedStream changes and drops events across arbitrary write boundaries
// and never shows heartbeats, end markers, or errors to an extension.
func TestHookedStream(t *testing.T) {
	chain := &hookChain{event: func(body []byte) ([]byte, error) {
		if bytes.Contains(body, []byte("drop")) {
			return nil, nil
		}
		return bytes.ReplaceAll(body, []byte("secret"), []byte("[gone]")), nil
	}}
	recorder := serveHooked(chain, HookedRequest{Protocol: protocol.ProtocolOpenAIChatCompletions}, func(c *gin.Context, _ []byte) {
		require.NoError(t, streamReply(c, "data: {\"text\":\"dr"))
		require.True(t, c.Writer.Written(), "accepted bytes forbid a retry even while they wait")
		require.NoError(t, streamReply(c, "op\"}\n\n: ping\n\nda", "ta: {\"text\":\"secret\"}\n\ndata: {\"error\":{\"message\":\"secret\"}}\n\n", "data: {\"text\":\"last\"}\n\ndata: [DONE]\n\n"))
	})
	require.Equal(t, ": ping\n\ndata: {\"text\":\"[gone]\"}\n\ndata: {\"error\":{\"message\":\"secret\"}}\n\ndata: {\"text\":\"last\"}\n\ndata: [DONE]\n\n", recorder.Body.String())
	require.Len(t, chain.events, 3)
}

// TestHookedStreamUnfinishedFrame delivers a last event without its blank line.
func TestHookedStreamUnfinishedFrame(t *testing.T) {
	recorder := serveHooked(&hookChain{event: swapHook("secret", "[gone]")}, HookedRequest{}, func(c *gin.Context, _ []byte) {
		require.NoError(t, streamReply(c, "data: {\"text\":\"secret\"}\n"))
	})
	require.Equal(t, "data: {\"text\":\"[gone]\"}\n", recorder.Body.String())
}

// TestHookedStreamFailure ends the stream with one protocol error and refuses
// every later write, so the handler drains the upstream for its usage.
func TestHookedStreamFailure(t *testing.T) {
	for source, marker := range map[protocol.ProtocolID]string{
		protocol.ProtocolOpenAIResponses:       "event: response.failed\n",
		protocol.ProtocolOpenAIChatCompletions: "event: error\n",
		protocol.ProtocolAnthropicMessages:     "event: error\ndata: {\"error\"",
		protocol.ProtocolGeminiGenerateContent: "\ndata: {\"error\":{\"code\":503",
		protocol.ProtocolGeminiInteractions:    "event: error\n",
	} {
		count := 0
		chain := &hookChain{event: func(body []byte) ([]byte, error) {
			if count++; count > 1 {
				return nil, errHookDown
			}
			return body, nil
		}}
		recorder := serveHooked(chain, HookedRequest{Protocol: source}, func(c *gin.Context, _ []byte) {
			require.NoError(t, streamReply(c, "data: {\"text\":\"one\"}\n\n"))
			_, err := c.Writer.WriteString("data: {\"text\":\"secret\"}\n\n")
			require.Error(t, err)
			_, err = c.Writer.WriteString("data: {\"text\":\"three\"}\n\n")
			require.Error(t, err)
		})
		body := recorder.Body.String()
		require.Contains(t, body, marker, source)
		require.NotContains(t, body, "secret")
		require.NotContains(t, body, "three")
		require.Equal(t, 2, strings.Count(body, "data: "), body)
		require.Len(t, chain.events, 2)
	}
}

// hookedSocket serves one connection through ClientFrames and returns the client side.
func hookedSocket(t *testing.T, chain *hookChain, session func(context.Context, WSClientFrames)) *coderws.Conn {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(TrafficHooks(chain))
	finished := make(chan struct{})
	engine.GET("/", func(c *gin.Context) {
		defer close(finished)
		conn, err := coderws.Accept(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		defer HookClientTurns(c.Request.Context(), c, hookedKey(), 5)()
		session(c.Request.Context(), ClientFrames(c, conn))
	})
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	client, response, err := coderws.Dial(t.Context(), server.URL, nil)
	require.NoError(t, err)
	if response.Body != nil {
		_ = response.Body.Close()
	}
	t.Cleanup(func() {
		_ = client.CloseNow()
		<-finished
	})
	return client
}

// sendText writes one client frame.
func sendText(t *testing.T, conn *coderws.Conn, frame string) {
	t.Helper()
	require.NoError(t, conn.Write(t.Context(), coderws.MessageText, []byte(frame)))
}

// TestHookedSocketTurns hooks every response.create frame and attributes stream
// events to their turn, while cancellation stays untouched.
func TestHookedSocketTurns(t *testing.T) {
	chain := &hookChain{request: swapHook("secret", "[gone]"), event: swapHook("secret", "[gone]")}
	received := make(chan string, 4)
	client := hookedSocket(t, chain, func(ctx context.Context, frames WSClientFrames) {
		for range 3 {
			_, body, err := frames.Read(ctx)
			if err != nil {
				return
			}
			received <- string(body)
			if gjson.GetBytes(body, "type").String() == "response.create" {
				for _, event := range []string{`{"type":"response.output_text.delta","delta":"secret"}`, `{"type":"response.completed","response":{"usage":{"total_tokens":3}}}`} {
					_ = frames.Write(ctx, int(coderws.MessageText), []byte(event))
				}
			}
		}
	})
	sendText(t, client, `{"type":"response.create","model":"m1","input":"secret"}`)
	require.JSONEq(t, `{"type":"response.create","model":"m1","input":"[gone]"}`, <-received)
	for _, want := range []string{`{"type":"response.output_text.delta","delta":"[gone]"}`, `{"type":"response.completed","response":{"usage":{"total_tokens":3}}}`} {
		_, event, err := client.Read(t.Context())
		require.NoError(t, err)
		require.JSONEq(t, want, string(event))
	}
	cancel := `{"type":"response.cancel","response_id":"resp_secret"}`
	sendText(t, client, cancel)
	require.Equal(t, cancel, <-received)
	sendText(t, client, `{"type":"response.create","model":"m2","input":"secret"}`)
	require.Contains(t, <-received, "[gone]")
	require.Len(t, chain.requests, 2)
	require.Equal(t, "m2", chain.calls[1].Model)
	require.Equal(t, int64(5), chain.calls[1].UserID)
	require.Eventually(t, func() bool { chain.mu.Lock(); defer chain.mu.Unlock(); return chain.closed == 2 }, 5*time.Second, 10*time.Millisecond)
}

// TestHookedSocketRefusal tells the client why and returns a close instruction to the session.
func TestHookedSocketRefusal(t *testing.T) {
	for _, test := range []struct {
		err    error
		code   string
		status int
	}{
		{&traffichook.Rejection{Status: 451, Message: "not allowed"}, "request_rejected_by_extension", 1008},
		{errHookDown, "gateway_extension_unavailable", 1013},
	} {
		result := make(chan error, 1)
		client := hookedSocket(t, &hookChain{request: failHook(test.err)}, func(ctx context.Context, frames WSClientFrames) {
			_, body, err := frames.Read(ctx)
			if body != nil {
				err = errors.New("refused content reached the session")
			}
			result <- err
		})
		sendText(t, client, `{"model":"m"}`)
		_, event, err := client.Read(t.Context())
		require.NoError(t, err)
		require.Equal(t, "error", gjson.GetBytes(event, "type").String())
		require.Equal(t, test.code, gjson.GetBytes(event, "error.code").String())
		var closed *gatewayws.ClientCloseError
		require.ErrorAs(t, <-result, &closed)
		require.Equal(t, test.status, closed.Status)
	}
}

// TestHookedSocketOutputFailure ends the connection and looks like a client
// disconnect to the session, which then settles usage.
func TestHookedSocketOutputFailure(t *testing.T) {
	result := make(chan error, 2)
	client := hookedSocket(t, &hookChain{event: failHook(errHookDown)}, func(ctx context.Context, frames WSClientFrames) {
		if _, _, err := frames.Read(ctx); err != nil {
			return
		}
		for range 2 {
			result <- frames.Write(ctx, int(coderws.MessageText), []byte(`{"type":"response.output_text.delta","delta":"secret"}`))
		}
		_, _, _ = frames.Read(ctx)
	})
	sendText(t, client, `{"type":"response.create","model":"m"}`)
	_, event, err := client.Read(t.Context())
	require.NoError(t, err)
	require.Equal(t, "gateway_extension_unavailable", gjson.GetBytes(event, "error.code").String())
	_, _, err = client.Read(t.Context())
	require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
	require.ErrorIs(t, <-result, net.ErrClosed)
	require.ErrorIs(t, <-result, net.ErrClosed)
}

// TestOnlyCancelsRequiresPlainFrame sends any cancellation with extra content through the hooks.
func TestOnlyCancelsRequiresPlainFrame(t *testing.T) {
	for frame, want := range map[string]bool{
		`{"type":"response.cancel"}`:                          true,
		`{"event_id":"e","type":"response.cancel"}`:           true,
		`{"type":"response.cancel","input":"x"}`:              false,
		`{"type":"response.cancel","type":"response.create"}`: false,
		`{"type":"response.create","type":"response.cancel"}`: false,
		`{"response_id":"r"}`:                                 false,
	} {
		require.Equal(t, want, onlyCancels([]byte(frame)), frame)
	}
}

// BenchmarkHookedStream compares one stream event without an extension registry,
// with an inactive registry, and with an extension that keeps every event.
func BenchmarkHookedStream(b *testing.B) {
	event := []byte("data: " + `{"type":"response.output_text.delta","delta":"text"}` + "\n\n")
	for name, registry := range map[string]traffichook.Registry{"none": nil, "inactive": &hookChain{inactive: true}, "active": benchmarkChain{}} {
		b.Run(name, func(b *testing.B) {
			serveHooked(registry, HookedRequest{}, func(c *gin.Context, _ []byte) {
				c.Header("Content-Type", "text/event-stream")
				b.ReportAllocs()
				for b.Loop() {
					_, _ = c.Writer.Write(event)
				}
			})
		})
	}
}

// The chain answers each step with the original content.
func (benchmarkChain) Active() bool                            { return true }
func (benchmarkChain) Open(traffichook.Call) traffichook.Chain { return benchmarkChain{} }
func (benchmarkChain) HandlesRequests() bool                   { return false }
func (benchmarkChain) HandlesResponses() bool                  { return false }
func (benchmarkChain) HandlesEvents() bool                     { return true }
func (benchmarkChain) Close()                                  {}
func (benchmarkChain) Request(_ context.Context, body []byte, _ traffichook.Check) ([]byte, error) {
	return body, nil
}

func (benchmarkChain) Response(_ context.Context, body []byte, _ traffichook.Check) ([]byte, error) {
	return body, nil
}

func (benchmarkChain) Event(_ context.Context, _ string, body []byte, _ traffichook.Check) ([]byte, error) {
	return body, nil
}
