package httpapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// loopGuarded runs one request behind the loop checks.
func loopGuarded(in HookedRequest, handler func(*gin.Context)) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(PikewayLoopGuard(func(context.Context) bool { return true }))
	engine.POST("/", func(c *gin.Context) {
		if _, ok := HookRequest(c, in); ok {
			handler(c)
		}
	})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
	return recorder
}

func chatChunk(text string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", text)
}

func chatRequest() HookedRequest {
	return HookedRequest{Protocol: protocol.ProtocolOpenAIChatCompletions, Operation: traffichook.OperationGenerate, Key: hookedKey(), Body: []byte(`{"model":"m","stream":true,"messages":[]}`)}
}

func TestPikewayLoopGuard_EndsAtAFrameBoundary(t *testing.T) {
	block := chatChunk(strings.Repeat("same line of text\n", 300))
	half := len(block) - 10
	var errs []error
	var gone bool
	recorder := loopGuarded(chatRequest(), func(c *gin.Context) {
		errs = append(errs,
			streamReply(c, chatChunk("hello")),
			streamReply(c, block[:half]),
			streamReply(c, block[half:]+chatChunk("partial")[:12]),
			streamReply(c, chatChunk("partial")[12:]),
			streamReply(c, chatChunk("late")))
		gone = c.Request.Context().Err() != nil
	})
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.NoError(t, errs[2], "an event must not be cut in half")
	require.ErrorIs(t, errs[3], errReplyLooped)
	require.ErrorIs(t, errs[4], errReplyLooped)
	require.True(t, gone, "the handler sees a client that left")
	body := recorder.Body.String()
	require.NotContains(t, body, "late")
	frames := strings.Split(strings.TrimSpace(body), "\n\n")
	last := frames[len(frames)-1]
	require.Contains(t, frames[len(frames)-2], "partial")
	require.Equal(t, "reply_loop", gjson.Get(last[strings.Index(last, "{"):], "error.code").String(), last)
}

func TestPikewayLoopGuard_LeavesOtherRepliesAlone(t *testing.T) {
	block := chatChunk(strings.Repeat("same line of text\n", 300))
	for name, tc := range map[string]struct {
		in     func(*HookedRequest)
		handle func(*gin.Context) error
	}{
		"complete in one write": {func(*HookedRequest) {}, func(c *gin.Context) error {
			return streamReply(c, block+"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n", "data: [DONE]\n\n")
		}},
		"JSON reply": {func(*HookedRequest) {}, func(c *gin.Context) error {
			c.Header("Content-Type", "application/json")
			_, err := c.Writer.WriteString(block)
			return err
		}},
		"token count": {func(in *HookedRequest) { in.Operation = traffichook.OperationCountTokens }, func(c *gin.Context) error { return streamReply(c, block, block) }},
	} {
		t.Run(name, func(t *testing.T) {
			in := chatRequest()
			tc.in(&in)
			recorder := loopGuarded(in, func(c *gin.Context) { require.NoError(t, tc.handle(c)) })
			require.NotContains(t, recorder.Body.String(), "reply_loop")
		})
	}
}

// loopSocket serves one guarded WebSocket and returns the client side.
func loopSocket(t *testing.T, session func(context.Context, WSClientFrames)) *coderws.Conn {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(PikewayLoopGuard(func(context.Context) bool { return true }))
	finished := make(chan struct{})
	engine.GET("/v1/responses", func(c *gin.Context) {
		defer close(finished)
		conn, err := coderws.Accept(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ClientFrames(c, conn) // adapters are created several times for one connection
		session(c.Request.Context(), ClientFrames(c, conn))
	})
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	client, response, err := coderws.Dial(t.Context(), server.URL+"/v1/responses", nil)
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

// TestPikewayLoopGuard_SocketContinuation pairs the calls of the replies with
// results that arrive alone.
func TestPikewayLoopGuard_SocketContinuation(t *testing.T) {
	frames := make(chan string, 20)
	client := loopSocket(t, func(ctx context.Context, conn WSClientFrames) {
		for i := 0; ; i++ {
			_, frame, err := conn.Read(ctx)
			if err != nil {
				return
			}
			frames <- string(frame)
			_ = conn.Write(ctx, int(coderws.MessageText), fmt.Appendf(nil, `{"type":"response.output_item.done","item":{"type":"function_call","call_id":"c%d","name":"read","arguments":"{}"}}`, i))
		}
	})
	sendText(t, client, `{"type":"response.create","model":"m","input":[{"role":"user","content":"go"}]}`)
	for i := range 9 {
		_, _, err := client.Read(t.Context())
		require.NoError(t, err)
		require.NotContains(t, <-frames, "This tool call")
		result := "same"
		if i == 8 {
			result = "different"
		}
		if i == 7 {
			sendText(t, client, fmt.Sprintf(`{"type":"response.create","previous_response_id":"r","input":[{"type":"function_call_output","call_id":"c%d","output":"same"}]}`, i))
			require.Contains(t, <-frames, "This tool call has now been made 8 times")
			frames <- ""
			continue
		}
		sendText(t, client, fmt.Sprintf(`{"type":"response.create","previous_response_id":"r","input":[{"type":"function_call_output","call_id":"c%d","output":%q}]}`, i, result))
	}
	require.NotContains(t, <-frames, "This tool call", "a changed result is progress")
}

func TestPikewayLoopGuard_SocketReply(t *testing.T) {
	result := make(chan error, 2)
	client := loopSocket(t, func(ctx context.Context, conn WSClientFrames) {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
		for range 2 {
			result <- conn.Write(ctx, int(coderws.MessageText), fmt.Appendf(nil, `{"type":"response.output_text.delta","delta":%q}`, strings.Repeat("same line of text\n", 300)))
		}
		_, _, _ = conn.Read(ctx)
	})
	client.SetReadLimit(1 << 20)
	sendText(t, client, `{"type":"response.create","model":"m","input":"hi"}`)
	_, _, err := client.Read(t.Context())
	require.NoError(t, err)
	_, event, err := client.Read(t.Context())
	require.NoError(t, err)
	require.Equal(t, "reply_loop", gjson.GetBytes(event, "error.code").String())
	_, _, err = client.Read(t.Context())
	require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
	require.ErrorIs(t, <-result, net.ErrClosed)
	require.ErrorIs(t, <-result, net.ErrClosed)
}
